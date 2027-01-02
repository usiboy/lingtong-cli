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
	"strconv"
	"strings"
)

const (
	BlueprintSchemaV1  = "lingtong-app-blueprint/1"
	BindingsSchemaV1   = "lingtong-page-bindings/1"
	PlanSchemaV1       = "lingtong-install-plan/1"
	StateSchemaV1      = "lingtong-installation-state/1"
	BindingsAnchor     = "<!-- LINGTONG_APP_BINDINGS_INJECT -->"
	DefaultBindingName = "window.__LT_APP_BINDINGS__"
	DefaultPKPrefix    = "sample::"
	DefaultAPIBase     = "/admin/ltapp"
	MaxParameters      = 64
	MaxTables          = 20
	MaxColumnsPerTable = 100
	MaxFolderDepth     = 5
	MaxPageBytes       = 512 * 1024
	MaxDemoFileBytes   = 256 * 1024
	MaxDemoRowsTable   = 200
	MaxDemoRowsTotal   = 500
)

// BaselineForbidRules are the 8 mandatory red-line rules from Spec v1.1 (#132 note 1590305).
var BaselineForbidRules = []string{
	"table_delete",
	"column_delete",
	"column_change_type",
	"primary_key_modify",
	"overwrite_preserve_columns",
	"auto_publish_page",
	"inject_credentials",
	"external_network_fetch",
}

// Blueprint represents a lingtong-app-blueprint/1 declarative application template.
type Blueprint struct {
	Schema             string              `json:"schema"`
	TemplateKey        string              `json:"templateKey"`
	TemplateVersion    string              `json:"templateVersion"`
	MinCliVersion      string              `json:"minCliVersion"`
	Target             TargetSpec          `json:"target"`
	Parameters         []ParameterDef      `json:"parameters"`
	Resources          ResourcesSpec       `json:"resources"`
	DemoData           *DemoDataSpec       `json:"demoData,omitempty"`
	IngestionContracts *IngestionContracts `json:"ingestionContracts,omitempty"`
	AIAdaptation       AIAdaptationSpec    `json:"aiAdaptation"`
}

// TargetSpec describes target application type, quotas, and publishing policy.
type TargetSpec struct {
	AppType            string             `json:"appType"`
	RequireHighMode    bool               `json:"requireHighMode,omitempty"`
	RequiredTableQuota int                `json:"requiredTableQuota,omitempty"`
	EditionPolicy      *EditionPolicySpec `json:"editionPolicy,omitempty"`
	PagePublishPolicy  string             `json:"pagePublishPolicy"`
}

// EditionPolicySpec encodes trial-edition and external-sync rules from Spec v1.1.
type EditionPolicySpec struct {
	TrialAllowed           bool   `json:"trialAllowed"`
	TrialTableLimit        int    `json:"trialTableLimit"`
	SameOriginReadOnly     bool   `json:"sameOriginReadOnly"`
	ExternalSyncMinEdition string `json:"externalSyncMinEdition,omitempty"`
}

// ParameterDef aligns with ai-material-admin ParameterDefinition plus blueprint csv_list format.
type ParameterDef struct {
	Key           string   `json:"key"`
	Label         string   `json:"label"`
	Type          string   `json:"type"`
	ValueFormat   string   `json:"valueFormat,omitempty"`
	Required      bool     `json:"required"`
	DefaultValue  string   `json:"defaultValue,omitempty"`
	AllowedValues []string `json:"allowedValues,omitempty"`
	Example       string   `json:"example,omitempty"`
	Sensitive     bool     `json:"sensitive,omitempty"`
	Description   string   `json:"description,omitempty"`
}

// ResourcesSpec holds declarative resources in the blueprint.
type ResourcesSpec struct {
	Folders []FolderSpec `json:"folders"`
	Tables  []TableSpec  `json:"tables"`
	Views   []ViewSpec   `json:"views"`
	Pages   []PageSpec   `json:"pages"`
}

// FolderSpec declares a folder node.
type FolderSpec struct {
	Key       string  `json:"key"`
	Name      string  `json:"name"`
	ParentKey *string `json:"parentKey"`
	Sort      int     `json:"sort"`
	Icon      string  `json:"icon,omitempty"`
}

// TableSpec declares a multi-dimensional table.
type TableSpec struct {
	Key             string   `json:"key"`
	Name            string   `json:"name"`
	SchemaFile      string   `json:"schemaFile"`
	FolderKey       *string  `json:"folderKey"`
	Sort            int      `json:"sort"`
	OpenHighMode    int      `json:"openHighMode"`
	Source          int      `json:"source,omitempty"`
	Type            int      `json:"type,omitempty"`
	OpenConnector   int      `json:"openConnector,omitempty"`
	PrimaryKey      string   `json:"primaryKey"`
	PreserveColumns []string `json:"preserveColumns,omitempty"`
}

// ViewSpec declares a table view.
type ViewSpec struct {
	Key            string `json:"key"`
	TableKey       string `json:"tableKey"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	GroupColumnKey string `json:"groupColumnKey,omitempty"`
	GroupAsc       bool   `json:"groupAsc"`
}

// PageSpec declares a custom page draft template.
type PageSpec struct {
	Key                string   `json:"key"`
	Name               string   `json:"name"`
	HTMLTemplate       string   `json:"htmlTemplate"`
	FolderKey          *string  `json:"folderKey"`
	Sort               int      `json:"sort"`
	Icon               string   `json:"icon,omitempty"`
	DependsOnTables    []string `json:"dependsOnTables,omitempty"`
	BindingTarget      string   `json:"bindingTarget,omitempty"`
	LegacyBindingAlias string   `json:"legacyBindingAlias,omitempty"`
}

// DemoDataSpec describes synthetic sample data datasets and hard limits.
type DemoDataSpec struct {
	EnabledByDefault bool             `json:"enabledByDefault,omitempty"`
	EnabledParam     string           `json:"enabledParam,omitempty"`
	PrimaryKeyPrefix string           `json:"primaryKeyPrefix,omitempty"`
	Limits           *DemoDataLimits  `json:"limits,omitempty"`
	Datasets         []DemoDataSetRef `json:"datasets"`
}

// DemoDataLimits caps sample dataset row counts and file size.
type DemoDataLimits struct {
	MaxRowsPerTable int `json:"maxRowsPerTable,omitempty"`
	MaxTotalRows    int `json:"maxTotalRows,omitempty"`
	MaxFileBytes    int `json:"maxFileBytes,omitempty"`
}

// DemoDataSetRef maps a table key to its JSON demo dataset file.
type DemoDataSetRef struct {
	TableKey string `json:"tableKey"`
	File     string `json:"file"`
	Mode     string `json:"mode,omitempty"`
}

// IngestionContracts accepts both v1.1 object form and v1.0 array form.
type IngestionContracts struct {
	DocFile      string                `json:"docFile,omitempty"`
	CSVTemplates []CSVTemplateRef      `json:"csvTemplates,omitempty"`
	LegacyItems  []LegacyIngestionItem `json:"legacyItems,omitempty"`
}

// CSVTemplateRef links a table key to a CSV import template file.
type CSVTemplateRef struct {
	TableKey string `json:"tableKey"`
	File     string `json:"file"`
}

// LegacyIngestionItem represents the v1.0 ingestionContracts array item shape.
type LegacyIngestionItem struct {
	TableKey           string   `json:"tableKey"`
	PrimaryKeyTemplate string   `json:"primaryKeyTemplate,omitempty"`
	PreserveColumns    []string `json:"preserveColumns,omitempty"`
	DocFile            string   `json:"docFile,omitempty"`
}

// UnmarshalJSON accepts either Spec v1.1 object or Spec v1.0 array.
func (ic *IngestionContracts) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var items []LegacyIngestionItem
		if err := json.Unmarshal(data, &items); err != nil {
			return fmt.Errorf("invalid ingestionContracts array: %w", err)
		}
		ic.LegacyItems = items
		return nil
	}
	type alias struct {
		DocFile      string           `json:"docFile,omitempty"`
		CSVTemplates []CSVTemplateRef `json:"csvTemplates,omitempty"`
	}
	var obj alias
	if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("invalid ingestionContracts object: %w", err)
	}
	ic.DocFile = obj.DocFile
	ic.CSVTemplates = obj.CSVTemplates
	return nil
}

// AIAdaptationSpec defines safety boundaries for AI pre/post-install adaptations.
type AIAdaptationSpec struct {
	PolicyVersion   string                    `json:"policyVersion"`
	Allow           map[string]bool           `json:"allow,omitempty"`
	Forbid          []string                  `json:"forbid"`
	ProtectedTables map[string]ProtectedTable `json:"protectedTables,omitempty"`
	PageInvariants  *PageInvariantsSpec       `json:"pageInvariants,omitempty"`
}

// ProtectedTable names invariants on a table's primary key and columns.
type ProtectedTable struct {
	PrimaryKey      string   `json:"primaryKey"`
	RequiredColumns []string `json:"requiredColumns,omitempty"`
	PreserveColumns []string `json:"preserveColumns,omitempty"`
}

// PageInvariantsSpec locks page API prefix, credentials, anchor, and publish mode.
type PageInvariantsSpec struct {
	APIPrefixAllowlist        []string `json:"apiPrefixAllowlist,omitempty"`
	RequireCredentialsInclude bool     `json:"requireCredentialsInclude,omitempty"`
	RequireBindingsAnchor     string   `json:"requireBindingsAnchor,omitempty"`
	PublishMode               string   `json:"publishMode,omitempty"`
}

// ColumnDef describes a column inside schemas/*.json.
type ColumnDef struct {
	ID                interface{}            `json:"id,omitempty"`
	Key               string                 `json:"key"`
	Title             string                 `json:"title"`
	Type              string                 `json:"type"`
	PrimaryKey        bool                   `json:"primaryKey,omitempty"`
	Show              *bool                  `json:"show,omitempty"`
	Width             int                    `json:"width,omitempty"`
	Align             string                 `json:"align,omitempty"`
	Fixed             string                 `json:"fixed,omitempty"`
	Description       string                 `json:"description,omitempty"`
	NumberFormat      string                 `json:"numberFormat,omitempty"`
	DateFormat        string                 `json:"dateFormat,omitempty"`
	Function          string                 `json:"function,omitempty"`
	FunctionFieldType string                 `json:"functionFieldType,omitempty"`
	KeyDisabled       *bool                  `json:"keyDisabled,omitempty"`
	TypeDisabled      *bool                  `json:"typeDisabled,omitempty"`
	DataDisabled      *bool                  `json:"dataDisabled,omitempty"`
	Options           interface{}            `json:"options,omitempty"`
	Extra             map[string]interface{} `json:"-"`
}

// LoadedBlueprint wraps a parsed blueprint along with resolved disk metadata.
type LoadedBlueprint struct {
	Blueprint  *Blueprint
	RootDir    string
	ContentDir string
	Path       string
	SHA256     string
	RawBytes   []byte
}

// ResolvedParams holds validated template parameters segregated from sensitive values.
type ResolvedParams struct {
	Raw       map[string]string
	Typed     map[string]interface{}
	Sensitive map[string]bool
}

// LocateBlueprint locates blueprint.json (directly or under content/) and optionally verifies
// lingtong-skills.lock.json blueprintSha256 if present.
func LocateBlueprint(dir string) (*LoadedBlueprint, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("template directory is required")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve directory %s: %w", dir, err)
	}

	candidates := []string{
		filepath.Join(absDir, "blueprint.json"),
		filepath.Join(absDir, "content", "blueprint.json"),
	}
	var bpPath string
	for _, c := range candidates {
		info, statErr := os.Stat(c)
		if statErr == nil && !info.IsDir() {
			bpPath = c
			break
		}
	}
	if bpPath == "" {
		return nil, fmt.Errorf("blueprint.json not found in %s or %s/content", absDir, absDir)
	}

	raw, err := os.ReadFile(bpPath)
	if err != nil {
		return nil, fmt.Errorf("read blueprint %s: %w", bpPath, err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])

	var bp Blueprint
	if err := json.Unmarshal(raw, &bp); err != nil {
		return nil, fmt.Errorf("parse blueprint %s: %w", bpPath, err)
	}

	contentDir := filepath.Dir(bpPath)
	if err := verifyLockfileBlueprintSHA(absDir, contentDir, bp.TemplateKey, digest); err != nil {
		return nil, err
	}

	return &LoadedBlueprint{
		Blueprint:  &bp,
		RootDir:    absDir,
		ContentDir: contentDir,
		Path:       bpPath,
		SHA256:     digest,
		RawBytes:   raw,
	}, nil
}

type skillsLockFile struct {
	BlueprintSHA256 string `json:"blueprintSha256"`
	BlueprintPath   string `json:"blueprintPath"`
	Materials       []struct {
		Slug            string `json:"slug"`
		MaterialID      string `json:"materialId"`
		BlueprintPath   string `json:"blueprintPath"`
		BlueprintSHA256 string `json:"blueprintSha256"`
	} `json:"materials"`
	Items map[string]struct {
		BlueprintPath   string `json:"blueprintPath"`
		BlueprintSHA256 string `json:"blueprintSha256"`
	} `json:"items"`
}

func verifyLockfileBlueprintSHA(rootDir, contentDir, templateKey, actualSHA string) error {
	searchDirs := []string{rootDir}
	parent := filepath.Dir(contentDir)
	if parent != rootDir {
		searchDirs = append(searchDirs, parent)
	}
	for _, d := range searchDirs {
		lockPath := filepath.Join(d, "lingtong-skills.lock.json")
		data, err := os.ReadFile(lockPath)
		if err != nil {
			continue
		}
		var lock skillsLockFile
		if err := json.Unmarshal(data, &lock); err != nil {
			return fmt.Errorf("parse lockfile %s: %w", lockPath, err)
		}
		if lock.BlueprintSHA256 != "" && !strings.EqualFold(lock.BlueprintSHA256, actualSHA) {
			return fmt.Errorf("blueprintSha256 mismatch against %s: lock=%s actual=%s", lockPath, lock.BlueprintSHA256, actualSHA)
		}
		for _, m := range lock.Materials {
			if m.BlueprintSHA256 == "" {
				continue
			}
			if m.Slug == "" || m.Slug == templateKey {
				if !strings.EqualFold(m.BlueprintSHA256, actualSHA) {
					return fmt.Errorf("blueprintSha256 mismatch for %s in %s: lock=%s actual=%s", templateKey, lockPath, m.BlueprintSHA256, actualSHA)
				}
			}
		}
		for k, item := range lock.Items {
			if item.BlueprintSHA256 == "" {
				continue
			}
			if k == templateKey || strings.Contains(item.BlueprintPath, "blueprint.json") {
				if !strings.EqualFold(item.BlueprintSHA256, actualSHA) {
					return fmt.Errorf("blueprintSha256 mismatch for %s in %s: lock=%s actual=%s", templateKey, lockPath, item.BlueprintSHA256, actualSHA)
				}
			}
		}
	}
	return nil
}

// ResolveSafeFile ensures relPath is relative, does not traverse outside baseDir, and returns full path.
func ResolveSafeFile(baseDir, relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", fmt.Errorf("empty relative file path")
	}
	if filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "\\") {
		return "", fmt.Errorf("absolute path not allowed: %s", relPath)
	}
	clean := filepath.Clean(filepath.FromSlash(relPath))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path traversal not allowed: %s", relPath)
	}
	full := filepath.Join(baseDir, clean)
	rel, err := filepath.Rel(baseDir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes content directory: %s", relPath)
	}
	return full, nil
}

// ReadParamOverrides reads a flat JSON map of parameter overrides from disk.
func ReadParamOverrides(path string) (map[string]interface{}, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read params file %s: %w", path, err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse params file %s: %w", path, err)
	}
	return m, nil
}

// ResolveParams merges blueprint parameter defaults with user overrides, parses csv_list values,
// validates constraints, and separates sensitive parameters out of non-sensitive outputs.
func ResolveParams(bp *Blueprint, overrides map[string]interface{}) (*ResolvedParams, []ValidationIssue) {
	issues := make([]ValidationIssue, 0)
	declared := make(map[string]ParameterDef, len(bp.Parameters))
	for _, p := range bp.Parameters {
		declared[p.Key] = p
	}
	for k := range overrides {
		if _, ok := declared[k]; !ok {
			issues = append(issues, ValidationIssue{
				Code:    "PARAM_UNDECLARED",
				Field:   "params." + k,
				Message: fmt.Sprintf("parameter %q is not declared in blueprint.parameters", k),
			})
		}
	}

	rawOut := make(map[string]string, len(bp.Parameters))
	typedOut := make(map[string]interface{}, len(bp.Parameters))
	sensitive := make(map[string]bool)

	for _, p := range bp.Parameters {
		if p.Sensitive {
			sensitive[p.Key] = true
			continue
		}
		rawVal := p.DefaultValue
		hasVal := rawVal != ""
		if overrides != nil {
			if ov, exists := overrides[p.Key]; exists && ov != nil {
				switch v := ov.(type) {
				case string:
					rawVal = v
					hasVal = true
				case bool:
					rawVal = strconv.FormatBool(v)
					hasVal = true
				case float64:
					rawVal = strconv.FormatFloat(v, 'f', -1, 64)
					hasVal = true
				case []string:
					if p.ValueFormat != "csv_list" {
						issues = append(issues, ValidationIssue{
							Code:    "PARAM_TYPE_MISMATCH",
							Field:   "params." + p.Key,
							Message: fmt.Sprintf("array override is only allowed when valueFormat=csv_list"),
						})
						continue
					}
					parts := make([]string, 0, len(v))
					for _, elem := range v {
						s := strings.TrimSpace(elem)
						if s != "" {
							parts = append(parts, s)
						}
					}
					rawVal = strings.Join(parts, ",")
					hasVal = true
				case []interface{}:
					if p.ValueFormat != "csv_list" {
						issues = append(issues, ValidationIssue{
							Code:    "PARAM_TYPE_MISMATCH",
							Field:   "params." + p.Key,
							Message: fmt.Sprintf("array override is only allowed when valueFormat=csv_list"),
						})
						continue
					}
					parts := make([]string, 0, len(v))
					for _, elem := range v {
						s, ok := elem.(string)
						if !ok {
							issues = append(issues, ValidationIssue{
								Code:    "PARAM_TYPE_MISMATCH",
								Field:   "params." + p.Key,
								Message: fmt.Sprintf("csv_list array elements must be strings"),
							})
							parts = nil
							break
						}
						s = strings.TrimSpace(s)
						if s != "" {
							parts = append(parts, s)
						}
					}
					if parts != nil {
						rawVal = strings.Join(parts, ",")
						hasVal = true
					}
				default:
					issues = append(issues, ValidationIssue{
						Code:    "PARAM_TYPE_MISMATCH",
						Field:   "params." + p.Key,
						Message: fmt.Sprintf("unsupported override type for parameter %q", p.Key),
					})
					continue
				}
			}
		}

		if p.Required && !hasVal {
			issues = append(issues, ValidationIssue{
				Code:    "PARAM_REQUIRED",
				Field:   "params." + p.Key,
				Message: fmt.Sprintf("required parameter %q is missing", p.Key),
			})
			continue
		}

		if len(p.AllowedValues) > 0 && hasVal {
			matched := false
			for _, allowed := range p.AllowedValues {
				if rawVal == allowed {
					matched = true
					break
				}
			}
			if !matched {
				issues = append(issues, ValidationIssue{
					Code:    "PARAM_NOT_ALLOWED",
					Field:   "params." + p.Key,
					Message: fmt.Sprintf("value %q is not in allowedValues for %q", rawVal, p.Key),
				})
				continue
			}
		}

		switch p.Type {
		case "boolean":
			if !hasVal {
				typedOut[p.Key] = false
				rawOut[p.Key] = "false"
			} else {
				b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(rawVal)))
				if err != nil {
					issues = append(issues, ValidationIssue{
						Code:    "PARAM_INVALID_BOOL",
						Field:   "params." + p.Key,
						Message: fmt.Sprintf("parameter %q must be boolean, got %q", p.Key, rawVal),
					})
					continue
				}
				typedOut[p.Key] = b
				rawOut[p.Key] = strconv.FormatBool(b)
			}
		case "number":
			if !hasVal {
				typedOut[p.Key] = 0.0
				rawOut[p.Key] = "0"
			} else {
				n, err := strconv.ParseFloat(strings.TrimSpace(rawVal), 64)
				if err != nil {
					issues = append(issues, ValidationIssue{
						Code:    "PARAM_INVALID_NUMBER",
						Field:   "params." + p.Key,
						Message: fmt.Sprintf("parameter %q must be numeric, got %q", p.Key, rawVal),
					})
					continue
				}
				typedOut[p.Key] = n
				rawOut[p.Key] = strings.TrimSpace(rawVal)
			}
		case "string", "date", "text":
			if p.ValueFormat == "csv_list" {
				items := ParseCSVList(rawVal)
				typedOut[p.Key] = items
				rawOut[p.Key] = strings.Join(items, ",")
			} else {
				typedOut[p.Key] = rawVal
				rawOut[p.Key] = rawVal
			}
		default:
			issues = append(issues, ValidationIssue{
				Code:    "PARAM_UNSUPPORTED_TYPE",
				Field:   "params." + p.Key,
				Message: fmt.Sprintf("parameter %q has unsupported type %q (allowed: string, number, boolean, date, text)", p.Key, p.Type),
			})
		}
	}

	return &ResolvedParams{
		Raw:       rawOut,
		Typed:     typedOut,
		Sensitive: sensitive,
	}, issues
}

// ParseCSVList splits a comma-separated string into trimmed, non-empty elements.
func ParseCSVList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		s := strings.TrimSpace(part)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// IsDemoEnabled evaluates whether demo data seeding is enabled by parameters.
func IsDemoEnabled(bp *Blueprint, params *ResolvedParams) bool {
	if bp.DemoData == nil || len(bp.DemoData.Datasets) == 0 {
		return false
	}
	if bp.DemoData.EnabledParam != "" {
		if v, ok := params.Typed[bp.DemoData.EnabledParam]; ok {
			if b, ok := v.(bool); ok {
				return b
			}
		}
		if raw, ok := params.Raw[bp.DemoData.EnabledParam]; ok {
			b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(raw)))
			if err == nil {
				return b
			}
		}
	}
	return bp.DemoData.EnabledByDefault
}

// DemoPKPrefix returns the effective synthetic primary key prefix (default: "sample::").
func DemoPKPrefix(bp *Blueprint) string {
	if bp.DemoData != nil && strings.TrimSpace(bp.DemoData.PrimaryKeyPrefix) != "" {
		return bp.DemoData.PrimaryKeyPrefix
	}
	return DefaultPKPrefix
}

// SHA256Hex returns the lowercase hex SHA-256 digest of s.
func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
