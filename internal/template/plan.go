// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"fmt"
	"os"
	"strings"
)

// PlanAction describes one planned resource operation in a dry-run install plan.
type PlanAction struct {
	Kind      string `json:"kind"` // folder, table, view, page, demoData
	Key       string `json:"key"`
	Name      string `json:"name"`
	Action    string `json:"action"` // create, skip, resume, seed
	ParentKey string `json:"parentKey,omitempty"`
	TableKey  string `json:"tableKey,omitempty"`
	RowCount  int    `json:"rowCount,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// QuotaCheck records the tenant remaining table quota verification result.
type QuotaCheck struct {
	ExistingTables     int    `json:"existingTables"`
	TablesToCreate     int    `json:"tablesToCreate"`
	RequiredTableQuota int    `json:"requiredTableQuota"`
	TableLimit         int    `json:"tableLimit"`
	RemainingBefore    int    `json:"remainingBefore"`
	RemainingAfter     int    `json:"remainingAfter"`
	TrialAllowed       bool   `json:"trialAllowed"`
	OK                 bool   `json:"ok"`
	Message            string `json:"message,omitempty"`
}

// InstallPlan is the read-only artifact produced by template plan (lingtong-install-plan/1).
type InstallPlan struct {
	Schema          string                 `json:"schema"`
	InstallationKey string                 `json:"installationKey"`
	Host            string                 `json:"host"`
	AppID           int                    `json:"appId"`
	InstanceSlug    string                 `json:"instanceSlug"`
	TemplateDir     string                 `json:"templateDir"`
	ContentDir      string                 `json:"contentDir"`
	BlueprintPath   string                 `json:"blueprintPath"`
	BlueprintSHA256 string                 `json:"blueprintSha256"`
	TemplateKey     string                 `json:"templateKey"`
	TemplateVersion string                 `json:"templateVersion"`
	PublishPolicy   string                 `json:"publishPolicy"`
	ParamsRaw       map[string]string      `json:"paramsRaw"`
	ParamsTyped     map[string]interface{} `json:"paramsTyped"`
	DemoEnabled     bool                   `json:"demoEnabled"`
	Quota           QuotaCheck             `json:"quota"`
	Collisions      []string               `json:"collisions"`
	Actions         []PlanAction           `json:"actions"`
}

// PlanOptions configures BuildPlan.
type PlanOptions struct {
	Dir          string
	Host         string
	AppID        int
	InstanceSlug string
	ParamsFile   string
	StateFile    string
	TableQuota   int // Optional override; defaults to blueprint.target.editionPolicy.trialTableLimit
}

// BuildPlan performs offline validation plus strictly read-only remote inspection to construct an InstallPlan.
func BuildPlan(api LingtongAPI, opts PlanOptions) (*InstallPlan, error) {
	if strings.TrimSpace(opts.InstanceSlug) == "" {
		return nil, fmt.Errorf("--instance is required")
	}
	report, loaded, resolved, err := ValidateDir(opts.Dir, opts.ParamsFile)
	if err != nil {
		return nil, err
	}
	if !report.OK {
		return nil, fmt.Errorf("template validation failed (%d issues): %s", len(report.Issues), report.Issues[0].Error())
	}
	bp := loaded.Blueprint

	appID := opts.AppID
	if appID <= 0 {
		appID, err = api.GetMultiTableAppID()
		if err != nil {
			return nil, fmt.Errorf("resolve multi-table appId: %w", err)
		}
	}

	resources, err := api.ListAppResources(appID)
	if err != nil {
		return nil, fmt.Errorf("list app resources: %w", err)
	}
	tables, err := api.ListTables(appID)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}

	var existingState *InstallationState
	if opts.StateFile != "" {
		if st, loadErr := LoadState(opts.StateFile); loadErr == nil {
			existingState = st
		} else if !os.IsNotExist(loadErr) {
			return nil, loadErr
		}
	}

	existingFolderNames := map[string]bool{}
	existingPageNames := map[string]bool{}
	for _, r := range resources {
		switch r.ResourceType {
		case "folder":
			existingFolderNames[r.Name] = true
		case "page":
			existingPageNames[r.Name] = true
		}
	}
	existingTableNames := map[string]bool{}
	for _, t := range tables {
		existingTableNames[t.Name] = true
	}

	collisions := make([]string, 0)
	actions := make([]PlanAction, 0)
	tablesToCreate := 0

	for _, fld := range bp.Resources.Folders {
		name, err := RenderName(fld.Name, resolved.Raw)
		if err != nil {
			return nil, err
		}
		parentKey := ""
		if fld.ParentKey != nil {
			parentKey = *fld.ParentKey
		}
		act := "create"
		reason := ""
		if existingState != nil {
			if fs, ok := existingState.Resources.Folders[fld.Key]; ok && fs.Status == StatusVerified {
				act = "skip"
				reason = "already verified in state"
			} else if ok && fs.FolderID > 0 {
				act = "resume"
				reason = "folder already created in state"
			}
		}
		if act == "create" && existingFolderNames[name] {
			collisions = append(collisions, fmt.Sprintf("folder %q already exists in app %d", name, appID))
		}
		actions = append(actions, PlanAction{Kind: "folder", Key: fld.Key, Name: name, Action: act, ParentKey: parentKey, Reason: reason})
	}

	for _, tbl := range bp.Resources.Tables {
		name, err := RenderName(tbl.Name, resolved.Raw)
		if err != nil {
			return nil, err
		}
		act := "create"
		reason := ""
		if existingState != nil {
			if ts, ok := existingState.Resources.Tables[tbl.Key]; ok && ts.Status == StatusVerified {
				act = "skip"
				reason = "already verified in state"
			} else if ok && ts.BasicDataID > 0 {
				act = "resume"
				reason = "table already created in state"
			}
		}
		if act == "create" {
			tablesToCreate++
			if existingTableNames[name] {
				collisions = append(collisions, fmt.Sprintf("table %q already exists in app %d", name, appID))
			}
		}
		actions = append(actions, PlanAction{Kind: "table", Key: tbl.Key, Name: name, Action: act, Reason: reason})
	}

	for _, vw := range bp.Resources.Views {
		name, err := RenderName(vw.Name, resolved.Raw)
		if err != nil {
			return nil, err
		}
		act := "create"
		reason := ""
		if existingState != nil {
			if vs, ok := existingState.Resources.Views[vw.Key]; ok && vs.Status == StatusVerified {
				act = "skip"
				reason = "already verified in state"
			}
		}
		actions = append(actions, PlanAction{Kind: "view", Key: vw.Key, Name: name, Action: act, TableKey: vw.TableKey, Reason: reason})
	}

	for _, pg := range bp.Resources.Pages {
		name, err := RenderName(pg.Name, resolved.Raw)
		if err != nil {
			return nil, err
		}
		act := "create"
		reason := ""
		if existingState != nil {
			if ps, ok := existingState.Resources.Pages[pg.Key]; ok && ps.Status == StatusVerified {
				act = "skip"
				reason = "already verified in state"
			} else if ok && ps.PageID > 0 {
				act = "resume"
				reason = "page exists in state; will verify or save draft without duplicate create"
			}
		}
		if act == "create" && existingPageNames[name] {
			collisions = append(collisions, fmt.Sprintf("page %q already exists in app %d", name, appID))
		}
		actions = append(actions, PlanAction{Kind: "page", Key: pg.Key, Name: name, Action: act, Reason: reason})
	}

	demoEnabled := IsDemoEnabled(bp, resolved)
	if demoEnabled && bp.DemoData != nil {
		for _, ds := range bp.DemoData.Datasets {
			actions = append(actions, PlanAction{Kind: "demoData", Key: ds.TableKey, Name: ds.File, Action: "seed", TableKey: ds.TableKey, Reason: "only if target table is empty"})
		}
	}

	requiredQuota := bp.Target.RequiredTableQuota
	if requiredQuota <= 0 {
		requiredQuota = len(bp.Resources.Tables)
	}
	tableLimit := opts.TableQuota
	trialAllowed := false
	if bp.Target.EditionPolicy != nil {
		trialAllowed = bp.Target.EditionPolicy.TrialAllowed
		if tableLimit <= 0 && bp.Target.EditionPolicy.TrialTableLimit > 0 {
			tableLimit = bp.Target.EditionPolicy.TrialTableLimit
		}
	}
	quota := QuotaCheck{
		ExistingTables:     len(tables),
		TablesToCreate:     tablesToCreate,
		RequiredTableQuota: requiredQuota,
		TableLimit:         tableLimit,
		TrialAllowed:       trialAllowed,
		OK:                 true,
	}
	if tableLimit > 0 {
		quota.RemainingBefore = tableLimit - len(tables)
		quota.RemainingAfter = quota.RemainingBefore - tablesToCreate
		if tablesToCreate > quota.RemainingBefore {
			quota.OK = false
			quota.Message = fmt.Sprintf(
				"insufficient remaining table quota: need %d new table(s), existing=%d, limit=%d, remaining=%d",
				tablesToCreate, len(tables), tableLimit, quota.RemainingBefore,
			)
		}
	}

	plan := &InstallPlan{
		Schema:          PlanSchemaV1,
		InstallationKey: ComputeInstallationKey(opts.Host, appID, bp.TemplateKey, opts.InstanceSlug),
		Host:            strings.TrimRight(strings.TrimSpace(opts.Host), "/"),
		AppID:           appID,
		InstanceSlug:    opts.InstanceSlug,
		TemplateDir:     loaded.RootDir,
		ContentDir:      loaded.ContentDir,
		BlueprintPath:   loaded.Path,
		BlueprintSHA256: loaded.SHA256,
		TemplateKey:     bp.TemplateKey,
		TemplateVersion: bp.TemplateVersion,
		PublishPolicy:   bp.Target.PagePublishPolicy,
		ParamsRaw:       resolved.Raw,
		ParamsTyped:     resolved.Typed,
		DemoEnabled:     demoEnabled,
		Quota:           quota,
		Collisions:      collisions,
		Actions:         actions,
	}

	if !quota.OK {
		return plan, fmt.Errorf("%s", quota.Message)
	}
	if len(collisions) > 0 {
		return plan, fmt.Errorf("resource name collision detected: %s", strings.Join(collisions, "; "))
	}
	return plan, nil
}
