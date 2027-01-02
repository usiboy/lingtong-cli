// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	StatusPending  = "PENDING"
	StatusCreating = "CREATING"
	StatusCreated  = "CREATED"
	StatusVerified = "VERIFIED"
	StatusFailed   = "FAILED"
)

// InstallationState is persisted locally as lingtong-installation-state/1 (mode 0600, zero tokens).
type InstallationState struct {
	Schema          string                 `json:"schema"`
	InstallationKey string                 `json:"installationKey"`
	InstanceSlug    string                 `json:"instanceSlug"`
	Host            string                 `json:"host"`
	AppID           int                    `json:"appId"`
	Template        TemplateRef            `json:"template"`
	Params          map[string]interface{} `json:"params"`
	Status          string                 `json:"status"`
	Resources       StateResources         `json:"resources"`
	History         []HistoryEntry         `json:"history"`
}

// TemplateRef identifies the installed blueprint revision.
type TemplateRef struct {
	Key             string `json:"key"`
	Version         string `json:"version"`
	BlueprintSHA256 string `json:"blueprintSha256"`
}

// StateResources tracks lifecycle and remote IDs for every managed resource.
type StateResources struct {
	Folders map[string]FolderState `json:"folders"`
	Tables  map[string]TableState  `json:"tables"`
	Views   map[string]ViewState   `json:"views"`
	Pages   map[string]PageState   `json:"pages"`
}

// FolderState tracks a managed folder.
type FolderState struct {
	Status     string `json:"status"`
	FolderID   int    `json:"folderId,omitempty"`
	Name       string `json:"name"`
	ParentKey  string `json:"parentKey,omitempty"`
	Customized bool   `json:"customized"`
	CreatedNew bool   `json:"createdNew,omitempty"`
	LastError  string `json:"lastError,omitempty"`
}

// TableState tracks a managed table and its schema ID/version/column mappings.
type TableState struct {
	Status         string            `json:"status"`
	BasicDataID    int               `json:"basicDataId,omitempty"`
	SchemaID       int               `json:"schemaId,omitempty"`
	Version        int               `json:"version,omitempty"`
	Name           string            `json:"name"`
	PrimaryKey     string            `json:"primaryKey,omitempty"`
	KeyToID        map[string]string `json:"keyToId,omitempty"`
	IDToKey        map[string]string `json:"idToKey,omitempty"`
	DemoRowsSeeded int               `json:"demoRowsSeeded,omitempty"`
	Customized     bool              `json:"customized"`
	CreatedNew     bool              `json:"createdNew,omitempty"`
	LastError      string            `json:"lastError,omitempty"`
}

// ViewState tracks a managed table view.
type ViewState struct {
	Status        string `json:"status"`
	ViewID        int    `json:"viewId,omitempty"`
	TableKey      string `json:"tableKey"`
	Name          string `json:"name"`
	GroupColumnID string `json:"groupColumnId,omitempty"`
	CreatedNew    bool   `json:"createdNew,omitempty"`
	LastError     string `json:"lastError,omitempty"`
}

// PageState tracks a managed custom page draft (never auto-published).
type PageState struct {
	Status             string `json:"status"`
	PageID             int    `json:"pageId,omitempty"`
	Name               string `json:"name"`
	DraftVersionNo     int    `json:"draftVersionNo"`
	PublishedVersionNo int    `json:"publishedVersionNo"`
	RenderedSHA256     string `json:"renderedSha256,omitempty"`
	Customized         bool   `json:"customized"`
	CreatedNew         bool   `json:"createdNew,omitempty"`
	LastError          string `json:"lastError,omitempty"`
}

// HistoryEntry appends an audit trail record to the local state file.
type HistoryEntry struct {
	At      string `json:"at"`
	Action  string `json:"action"`
	Result  string `json:"result"`
	Message string `json:"message,omitempty"`
}

// ComputeInstallationKey computes sha256(normalizedHost + "|" + appId + "|" + templateKey + "|" + instanceSlug).
func ComputeInstallationKey(host string, appID int, templateKey, instanceSlug string) string {
	norm := strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), "/")
	raw := fmt.Sprintf("%s|%d|%s|%s", norm, appID, templateKey, instanceSlug)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// DefaultStatePath returns ~/.config/lingtong/installations/<hostHash>/<appId>/<instanceSlug>.state.json.
func DefaultStatePath(host string, appID int, instanceSlug string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	norm := strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), "/")
	hostHash := SHA256Hex(norm)[:16]
	return filepath.Join(home, ".config", "lingtong", "installations", hostHash, fmt.Sprintf("%d", appID), instanceSlug+".state.json"), nil
}

// NewInstallationState initializes an empty state ledger for a planned installation.
func NewInstallationState(host string, appID int, instanceSlug string, tmpl TemplateRef, params map[string]interface{}) *InstallationState {
	return &InstallationState{
		Schema:          StateSchemaV1,
		InstallationKey: ComputeInstallationKey(host, appID, tmpl.Key, instanceSlug),
		InstanceSlug:    instanceSlug,
		Host:            strings.TrimRight(strings.TrimSpace(host), "/"),
		AppID:           appID,
		Template:        tmpl,
		Params:          cloneMap(params),
		Status:          StatusPending,
		Resources: StateResources{
			Folders: map[string]FolderState{},
			Tables:  map[string]TableState{},
			Views:   map[string]ViewState{},
			Pages:   map[string]PageState{},
		},
		History: []HistoryEntry{},
	}
}

// LoadState reads an installation state ledger from disk.
func LoadState(path string) (*InstallationState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st InstallationState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("parse state file %s: %w", path, err)
	}
	if st.Schema != StateSchemaV1 {
		return nil, fmt.Errorf("unsupported state schema %q in %s", st.Schema, path)
	}
	if st.Resources.Folders == nil {
		st.Resources.Folders = map[string]FolderState{}
	}
	if st.Resources.Tables == nil {
		st.Resources.Tables = map[string]TableState{}
	}
	if st.Resources.Views == nil {
		st.Resources.Views = map[string]ViewState{}
	}
	if st.Resources.Pages == nil {
		st.Resources.Pages = map[string]PageState{}
	}
	return &st, nil
}

// SaveStateAtomic scans for credential literals and atomically persists state with 0600 permissions.
func SaveStateAtomic(path string, st *InstallationState) error {
	if st.Params == nil {
		st.Params = map[string]interface{}{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	data = append(data, '\n')
	if issues := ScanSecretLiteralsOnly(path, string(data)); len(issues) > 0 {
		return fmt.Errorf("refusing to write state file containing credential-like content: %s", issues[0].Error())
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create state dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file: %w", err)
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp state file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp state file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename state file: %w", err)
	}
	_ = os.Chmod(path, 0600)
	success = true
	return nil
}

// AppendHistory records an action timestamped in UTC RFC3339.
func (st *InstallationState) AppendHistory(action, result, message string) {
	st.History = append(st.History, HistoryEntry{
		At:      time.Now().UTC().Format(time.RFC3339),
		Action:  action,
		Result:  result,
		Message: message,
	})
}

func cloneMap(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
