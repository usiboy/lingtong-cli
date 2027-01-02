// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const demoBatchSize = 100

// InstallOptions configures ExecuteInstall.
type InstallOptions struct {
	Plan           *InstallPlan
	StateFile      string
	RollbackOnFail bool
	TableQuota     int
}

// InstallResult summarizes the completed installation.
type InstallResult struct {
	OK              bool               `json:"ok"`
	InstallationKey string             `json:"installationKey"`
	StateFile       string             `json:"stateFile"`
	AppID           int                `json:"appId"`
	Status          string             `json:"status"`
	PublishPolicy   string             `json:"publishPolicy"`
	CreatedFolders  int                `json:"createdFolders"`
	CreatedTables   int                `json:"createdTables"`
	CreatedViews    int                `json:"createdViews"`
	CreatedPages    int                `json:"createdPages"`
	SeededRows      int                `json:"seededRows"`
	SkippedVerified int                `json:"skippedVerified"`
	State           *InstallationState `json:"state"`
}

// ExecuteInstall executes the declarative DAG install (folders -> tables -> views -> pages draft -> sort -> demoData).
// It enforces draft_only (never calls /page/publish), persists state after every resource for crash resume,
// performs mandatory schema & byte-for-byte page draft read-back verification, and refuses to overwrite conflicting drafts.
func ExecuteInstall(api LingtongAPI, opts InstallOptions) (*InstallResult, error) {
	plan := opts.Plan
	if plan == nil {
		return nil, fmt.Errorf("install plan is required")
	}
	if plan.Schema != PlanSchemaV1 {
		return nil, fmt.Errorf("unsupported plan schema %q", plan.Schema)
	}
	if plan.PublishPolicy != "draft_only" {
		return nil, fmt.Errorf("refusing to install with publishPolicy=%q (only \"draft_only\" allowed)", plan.PublishPolicy)
	}

	loaded, err := LocateBlueprint(plan.TemplateDir)
	if err != nil {
		return nil, err
	}
	if loaded.SHA256 != plan.BlueprintSHA256 {
		return nil, fmt.Errorf("blueprint changed since plan generation: plan=%s actual=%s", plan.BlueprintSHA256, loaded.SHA256)
	}
	bp := loaded.Blueprint
	if bp.Target.PagePublishPolicy != "draft_only" {
		return nil, fmt.Errorf("blueprint target.pagePublishPolicy must be \"draft_only\"")
	}
	report, _ := ValidateLoaded(loaded, plan.ParamsTyped)
	if !report.OK {
		return nil, fmt.Errorf("blueprint validation failed: %s", report.Issues[0].Error())
	}

	statePath := opts.StateFile
	if statePath == "" {
		statePath, err = DefaultStatePath(plan.Host, plan.AppID, plan.InstanceSlug)
		if err != nil {
			return nil, err
		}
	}

	var st *InstallationState
	if loadedState, loadErr := LoadState(statePath); loadErr == nil {
		if loadedState.InstallationKey != plan.InstallationKey {
			return nil, fmt.Errorf("state file installationKey mismatch: state=%s plan=%s", loadedState.InstallationKey, plan.InstallationKey)
		}
		st = loadedState
	} else if os.IsNotExist(loadErr) {
		st = NewInstallationState(
			plan.Host,
			plan.AppID,
			plan.InstanceSlug,
			TemplateRef{Key: bp.TemplateKey, Version: bp.TemplateVersion, BlueprintSHA256: loaded.SHA256},
			plan.ParamsTyped,
		)
	} else {
		return nil, loadErr
	}

	st.Status = StatusCreating
	st.AppendHistory("install", "start", fmt.Sprintf("template=%s@%s", bp.TemplateKey, bp.TemplateVersion))
	if err := SaveStateAtomic(statePath, st); err != nil {
		return nil, err
	}

	result := &InstallResult{
		InstallationKey: st.InstallationKey,
		StateFile:       statePath,
		AppID:           plan.AppID,
		PublishPolicy:   "draft_only",
		State:           st,
	}

	var newFolders []int
	var newViews []int
	var newPages []int
	rollback := func() {
		if !opts.RollbackOnFail {
			return
		}
		// Reverse-delete ONLY newly created pages, views, and empty folders. Never delete tables.
		for i := len(newPages) - 1; i >= 0; i-- {
			_ = api.DeletePage(newPages[i])
		}
		for i := len(newViews) - 1; i >= 0; i-- {
			_ = api.DeleteView(newViews[i])
		}
		for i := len(newFolders) - 1; i >= 0; i-- {
			_ = api.DeleteFolder(newFolders[i])
		}
		st.AppendHistory("rollback", "done", fmt.Sprintf("deleted pages=%d views=%d folders=%d (tables protected)", len(newPages), len(newViews), len(newFolders)))
		_ = SaveStateAtomic(statePath, st)
	}

	fail := func(stepErr error) (*InstallResult, error) {
		st.Status = StatusFailed
		st.AppendHistory("install", "failed", stepErr.Error())
		_ = SaveStateAtomic(statePath, st)
		rollback()
		result.Status = st.Status
		return result, stepErr
	}

	// Stage 1: folders in topological order.
	orderedFolders, err := topoSortFolders(bp.Resources.Folders)
	if err != nil {
		return fail(err)
	}
	for _, fld := range orderedFolders {
		name, err := RenderName(fld.Name, plan.ParamsRaw)
		if err != nil {
			return fail(err)
		}
		existing, ok := st.Resources.Folders[fld.Key]
		if ok && existing.Status == StatusVerified && existing.FolderID > 0 {
			result.SkippedVerified++
			continue
		}
		if ok && existing.FolderID > 0 && (existing.Status == StatusCreated || existing.Status == StatusFailed) {
			existing.Status = StatusVerified
			existing.LastError = ""
			st.Resources.Folders[fld.Key] = existing
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
			continue
		}
		var parentID *int
		parentKey := ""
		if fld.ParentKey != nil && *fld.ParentKey != "" {
			parentKey = *fld.ParentKey
			pf := st.Resources.Folders[parentKey]
			if pf.FolderID <= 0 {
				return fail(fmt.Errorf("parent folder %q not created before %q", parentKey, fld.Key))
			}
			id := pf.FolderID
			parentID = &id
		}
		st.Resources.Folders[fld.Key] = FolderState{Status: StatusCreating, Name: name, ParentKey: parentKey}
		if err := SaveStateAtomic(statePath, st); err != nil {
			return fail(err)
		}
		fid, err := api.CreateFolder(plan.AppID, name, parentID, fld.Icon)
		if err != nil {
			st.Resources.Folders[fld.Key] = FolderState{Status: StatusFailed, Name: name, ParentKey: parentKey, LastError: err.Error()}
			return fail(fmt.Errorf("create folder %q: %w", fld.Key, err))
		}
		newFolders = append(newFolders, fid)
		st.Resources.Folders[fld.Key] = FolderState{Status: StatusVerified, FolderID: fid, Name: name, ParentKey: parentKey, CreatedNew: true}
		result.CreatedFolders++
		if err := SaveStateAtomic(statePath, st); err != nil {
			return fail(err)
		}
	}

	// Stage 2: tables (pre-check remaining table quota -> create table -> save schema -> mandatory read-back).
	pendingTables := 0
	for _, tbl := range bp.Resources.Tables {
		ts, ok := st.Resources.Tables[tbl.Key]
		if !ok || ts.BasicDataID <= 0 {
			pendingTables++
		}
	}
	if pendingTables > 0 {
		limit := opts.TableQuota
		if limit <= 0 && plan.Quota.TableLimit > 0 {
			limit = plan.Quota.TableLimit
		}
		if limit <= 0 && bp.Target.EditionPolicy != nil && bp.Target.EditionPolicy.TrialTableLimit > 0 {
			limit = bp.Target.EditionPolicy.TrialTableLimit
		}
		if limit > 0 {
			existingTables, err := api.ListTables(plan.AppID)
			if err != nil {
				return fail(fmt.Errorf("check table quota before install: %w", err))
			}
			remaining := limit - len(existingTables)
			if pendingTables > remaining {
				return fail(fmt.Errorf("insufficient remaining table quota: need %d new table(s), existing=%d, limit=%d, remaining=%d", pendingTables, len(existingTables), limit, remaining))
			}
		}
	}

	for _, tbl := range bp.Resources.Tables {
		name, err := RenderName(tbl.Name, plan.ParamsRaw)
		if err != nil {
			return fail(err)
		}
		existing, ok := st.Resources.Tables[tbl.Key]
		if ok && existing.Status == StatusVerified && existing.BasicDataID > 0 && existing.SchemaID > 0 {
			result.SkippedVerified++
			continue
		}
		cols, err := LoadSchemaColumns(loaded.ContentDir, tbl.SchemaFile)
		if err != nil {
			return fail(fmt.Errorf("load schema for table %q: %w", tbl.Key, err))
		}
		// Render controlled placeholders in column titles/descriptions.
		for i := range cols {
			if t, err := RenderName(cols[i].Title, plan.ParamsRaw); err == nil {
				cols[i].Title = t
			}
			if d, err := RenderName(cols[i].Description, plan.ParamsRaw); err == nil {
				cols[i].Description = d
			}
		}

		tableID := existing.BasicDataID
		createdNew := existing.CreatedNew
		if tableID <= 0 {
			st.Resources.Tables[tbl.Key] = TableState{Status: StatusCreating, Name: name, PrimaryKey: tbl.PrimaryKey}
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
			tableID, err = api.CreateTable(plan.AppID, name, tbl.Source, tbl.Type, tbl.OpenHighMode, tbl.OpenConnector)
			if err != nil {
				st.Resources.Tables[tbl.Key] = TableState{Status: StatusFailed, Name: name, PrimaryKey: tbl.PrimaryKey, LastError: err.Error()}
				return fail(fmt.Errorf("create table %q: %w", tbl.Key, err))
			}
			createdNew = true
			result.CreatedTables++
			st.Resources.Tables[tbl.Key] = TableState{Status: StatusCreated, BasicDataID: tableID, Name: name, PrimaryKey: tbl.PrimaryKey, CreatedNew: createdNew}
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
		}

		if existing.SchemaID <= 0 {
			snap, getErr := api.GetSchema(tableID)
			if getErr != nil || snap == nil || len(snap.Columns) == 0 {
				if err := api.SaveSchema(tableID, cols); err != nil {
					st.Resources.Tables[tbl.Key] = TableState{Status: StatusFailed, BasicDataID: tableID, Name: name, PrimaryKey: tbl.PrimaryKey, CreatedNew: createdNew, LastError: err.Error()}
					return fail(fmt.Errorf("save schema for table %q: %w", tbl.Key, err))
				}
				snap, err = api.GetSchema(tableID)
				if err != nil {
					st.Resources.Tables[tbl.Key] = TableState{Status: StatusFailed, BasicDataID: tableID, Name: name, PrimaryKey: tbl.PrimaryKey, CreatedNew: createdNew, LastError: err.Error()}
					return fail(fmt.Errorf("read back schema for table %q: %w", tbl.Key, err))
				}
			}
			st.Resources.Tables[tbl.Key] = TableState{
				Status:      StatusVerified,
				BasicDataID: tableID,
				SchemaID:    snap.SchemaID,
				Version:     snap.Version,
				Name:        name,
				PrimaryKey:  tbl.PrimaryKey,
				KeyToID:     snap.KeyToID,
				IDToKey:     snap.IDToKey,
				CreatedNew:  createdNew,
			}
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
		} else {
			existing.Status = StatusVerified
			existing.LastError = ""
			st.Resources.Tables[tbl.Key] = existing
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
		}
	}

	// Stage 3: views (resolve schemaId + groupColumnKey -> columnId, then read back list).
	for _, vw := range bp.Resources.Views {
		name, err := RenderName(vw.Name, plan.ParamsRaw)
		if err != nil {
			return fail(err)
		}
		existing, ok := st.Resources.Views[vw.Key]
		if ok && existing.Status == StatusVerified && existing.ViewID > 0 {
			result.SkippedVerified++
			continue
		}
		tblState := st.Resources.Tables[vw.TableKey]
		groupColID := ""
		if vw.GroupColumnKey != "" {
			groupColID = tblState.KeyToID[vw.GroupColumnKey]
			if groupColID == "" {
				return fail(fmt.Errorf("view %q: groupColumnKey %q not found in table %q keyToId", vw.Key, vw.GroupColumnKey, vw.TableKey))
			}
		}
		st.Resources.Views[vw.Key] = ViewState{Status: StatusCreating, TableKey: vw.TableKey, Name: name, GroupColumnID: groupColID}
		if err := SaveStateAtomic(statePath, st); err != nil {
			return fail(err)
		}
		vid, err := api.SaveView(tblState.SchemaID, name, vw.Type, groupColID, vw.GroupAsc)
		if err != nil {
			st.Resources.Views[vw.Key] = ViewState{Status: StatusFailed, TableKey: vw.TableKey, Name: name, GroupColumnID: groupColID, LastError: err.Error()}
			return fail(fmt.Errorf("save view %q: %w", vw.Key, err))
		}
		// Read back view list to confirm persistence and resolve ID if save omitted it.
		views, err := api.ListViews(tblState.SchemaID)
		if err != nil {
			st.Resources.Views[vw.Key] = ViewState{Status: StatusFailed, ViewID: vid, TableKey: vw.TableKey, Name: name, GroupColumnID: groupColID, LastError: err.Error()}
			return fail(fmt.Errorf("list views for table %q: %w", vw.TableKey, err))
		}
		foundID := 0
		for _, item := range views {
			if (vid > 0 && item.ID == vid) || item.Name == name {
				foundID = item.ID
				break
			}
		}
		if foundID <= 0 {
			return fail(fmt.Errorf("view %q not found after save read-back on table %q", vw.Key, vw.TableKey))
		}
		newViews = append(newViews, foundID)
		st.Resources.Views[vw.Key] = ViewState{Status: StatusVerified, ViewID: foundID, TableKey: vw.TableKey, Name: name, GroupColumnID: groupColID, CreatedNew: true}
		result.CreatedViews++
		if err := SaveStateAtomic(statePath, st); err != nil {
			return fail(err)
		}
	}

	// Stage 4: pages (draft_only; render + inject bindings + security scan + mandatory byte-for-byte read-back).
	tableBindings := make(map[string]TableBindings, len(st.Resources.Tables))
	for tKey, ts := range st.Resources.Tables {
		tableBindings[tKey] = TableBindings{
			BasicDataID: ts.BasicDataID,
			SchemaID:    ts.SchemaID,
			Version:     ts.Version,
			IDToKey:     ts.IDToKey,
			KeyToID:     ts.KeyToID,
		}
	}
	bindings := PageBindings{
		Schema:          BindingsSchemaV1,
		InstallationKey: st.InstallationKey,
		TemplateKey:     bp.TemplateKey,
		TemplateVersion: bp.TemplateVersion,
		APIBase:         DefaultAPIBase,
		Params:          plan.ParamsTyped,
		Tables:          tableBindings,
	}

	for _, pg := range bp.Resources.Pages {
		name, err := RenderName(pg.Name, plan.ParamsRaw)
		if err != nil {
			return fail(err)
		}
		existing, ok := st.Resources.Pages[pg.Key]
		if ok && existing.Status == StatusVerified && existing.PageID > 0 {
			result.SkippedVerified++
			continue
		}
		tmplPath, err := ResolveSafeFile(loaded.ContentDir, pg.HTMLTemplate)
		if err != nil {
			return fail(err)
		}
		tmplBytes, err := os.ReadFile(tmplPath)
		if err != nil {
			return fail(fmt.Errorf("read page template %s: %w", pg.HTMLTemplate, err))
		}
		finalHTML, err := RenderPageHTML(pg.HTMLTemplate, string(tmplBytes), plan.ParamsRaw, plan.ParamsTyped, bindings, pg.LegacyBindingAlias, bp.AIAdaptation.PageInvariants)
		if err != nil {
			return fail(err)
		}
		renderedSHA := SHA256Hex(finalHTML)

		pageID := existing.PageID
		createdNew := existing.CreatedNew
		baseVersionNo := 0

		if pageID > 0 {
			// Crash-resume path: inspect remote page before saving; NEVER duplicate-create or overwrite conflicts.
			meta, err := api.GetPage(pageID)
			if err != nil {
				return fail(fmt.Errorf("resume page %q (pageId=%d): get meta failed: %w", pg.Key, pageID, err))
			}
			if meta.DraftVersionNo > 0 {
				src, err := api.GetPageDraftSource(pageID)
				if err != nil {
					return fail(fmt.Errorf("resume page %q (pageId=%d): get draft failed: %w", pg.Key, pageID, err))
				}
				if src.HTMLContent == finalHTML {
					st.Resources.Pages[pg.Key] = PageState{
						Status:             StatusVerified,
						PageID:             pageID,
						Name:               name,
						DraftVersionNo:     src.VersionNo,
						PublishedVersionNo: meta.PublishedVersionNo,
						RenderedSHA256:     renderedSHA,
						CreatedNew:         createdNew,
					}
					if err := SaveStateAtomic(statePath, st); err != nil {
						return fail(err)
					}
					continue
				}
				if src.VersionNo != existing.DraftVersionNo {
					err := fmt.Errorf("page %q (pageId=%d) draft version conflict: state=%d remote=%d; aborting without overwrite", pg.Key, pageID, existing.DraftVersionNo, src.VersionNo)
					existing.Status = StatusFailed
					existing.LastError = err.Error()
					st.Resources.Pages[pg.Key] = existing
					return fail(err)
				}
				baseVersionNo = src.VersionNo
			}
		} else {
			var parentID *int
			if pg.FolderKey != nil && *pg.FolderKey != "" {
				fid := st.Resources.Folders[*pg.FolderKey].FolderID
				if fid > 0 {
					parentID = &fid
				}
			}
			st.Resources.Pages[pg.Key] = PageState{Status: StatusCreating, Name: name}
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
			pageID, err = api.CreatePage(plan.AppID, name, parentID, pg.Icon)
			if err != nil {
				st.Resources.Pages[pg.Key] = PageState{Status: StatusFailed, Name: name, LastError: err.Error()}
				return fail(fmt.Errorf("create page %q: %w", pg.Key, err))
			}
			createdNew = true
			result.CreatedPages++
			newPages = append(newPages, pageID)
			st.Resources.Pages[pg.Key] = PageState{Status: StatusCreated, PageID: pageID, Name: name, DraftVersionNo: 0, CreatedNew: true}
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
		}

		// Save draft ONLY (never call /page/publish!).
		saved, err := api.SavePageDraft(pageID, baseVersionNo, finalHTML)
		if err != nil {
			st.Resources.Pages[pg.Key] = PageState{Status: StatusFailed, PageID: pageID, Name: name, DraftVersionNo: baseVersionNo, CreatedNew: createdNew, LastError: err.Error()}
			return fail(fmt.Errorf("save draft for page %q (pageId=%d): %w", pg.Key, pageID, err))
		}
		if saved.PageID != pageID || saved.VersionNo <= baseVersionNo {
			err := fmt.Errorf("page %q save receipt mismatch: got pageId=%d versionNo=%d, want pageId=%d versionNo>%d", pg.Key, saved.PageID, saved.VersionNo, pageID, baseVersionNo)
			st.Resources.Pages[pg.Key] = PageState{Status: StatusFailed, PageID: pageID, Name: name, DraftVersionNo: baseVersionNo, CreatedNew: createdNew, LastError: err.Error()}
			return fail(err)
		}

		// Mandatory byte-for-byte read-back verification (page-api.md).
		readBack, err := api.GetPageDraftSource(pageID)
		if err != nil {
			st.Resources.Pages[pg.Key] = PageState{Status: StatusFailed, PageID: pageID, Name: name, DraftVersionNo: baseVersionNo, CreatedNew: createdNew, LastError: err.Error()}
			return fail(fmt.Errorf("read back draft for page %q (pageId=%d): %w", pg.Key, pageID, err))
		}
		if readBack.PageID != pageID || readBack.VersionNo != saved.VersionNo || readBack.HTMLContent != finalHTML {
			err := fmt.Errorf("page %q draft read-back mismatch: pageId=%d/%d versionNo=%d/%d htmlEqual=%t", pg.Key, readBack.PageID, pageID, readBack.VersionNo, saved.VersionNo, readBack.HTMLContent == finalHTML)
			st.Resources.Pages[pg.Key] = PageState{Status: StatusFailed, PageID: pageID, Name: name, DraftVersionNo: baseVersionNo, CreatedNew: createdNew, LastError: err.Error()}
			return fail(err)
		}

		st.Resources.Pages[pg.Key] = PageState{
			Status:         StatusVerified,
			PageID:         pageID,
			Name:           name,
			DraftVersionNo: saved.VersionNo,
			RenderedSHA256: renderedSHA,
			CreatedNew:     createdNew,
		}
		if err := SaveStateAtomic(statePath, st); err != nil {
			return fail(err)
		}
	}

	// Stage 5: sort resources and place tables into their declared folders.
	sortItems := make([]SortItem, 0, len(bp.Resources.Folders)+len(bp.Resources.Tables)+len(bp.Resources.Pages))
	for _, fld := range bp.Resources.Folders {
		fs := st.Resources.Folders[fld.Key]
		var parentID *int
		if fld.ParentKey != nil && *fld.ParentKey != "" {
			if pfs, ok := st.Resources.Folders[*fld.ParentKey]; ok && pfs.FolderID > 0 {
				id := pfs.FolderID
				parentID = &id
			}
		}
		sortItems = append(sortItems, SortItem{ResourceType: "folder", ResourceID: fs.FolderID, ParentFolderID: parentID, SortNum: fld.Sort})
	}
	for _, tbl := range bp.Resources.Tables {
		ts := st.Resources.Tables[tbl.Key]
		var parentID *int
		if tbl.FolderKey != nil && *tbl.FolderKey != "" {
			if pfs, ok := st.Resources.Folders[*tbl.FolderKey]; ok && pfs.FolderID > 0 {
				id := pfs.FolderID
				parentID = &id
			}
		}
		sortItems = append(sortItems, SortItem{ResourceType: "table", ResourceID: ts.BasicDataID, ParentFolderID: parentID, SortNum: tbl.Sort})
	}
	for _, pg := range bp.Resources.Pages {
		ps := st.Resources.Pages[pg.Key]
		var parentID *int
		if pg.FolderKey != nil && *pg.FolderKey != "" {
			if pfs, ok := st.Resources.Folders[*pg.FolderKey]; ok && pfs.FolderID > 0 {
				id := pfs.FolderID
				parentID = &id
			}
		}
		sortItems = append(sortItems, SortItem{ResourceType: "page", ResourceID: ps.PageID, ParentFolderID: parentID, SortNum: pg.Sort})
	}
	if len(sortItems) > 0 && (result.CreatedFolders > 0 || result.CreatedTables > 0 || result.CreatedPages > 0) {
		if err := api.UpdateResourceSort(plan.AppID, sortItems); err != nil {
			return fail(fmt.Errorf("update resource sort: %w", err))
		}
	}

	// Stage 6: seed demo data only when enabled and target table is empty (strict sample:: PK prefix).
	if plan.DemoEnabled && bp.DemoData != nil {
		pkPrefix := DemoPKPrefix(bp)
		for _, ds := range bp.DemoData.Datasets {
			ts := st.Resources.Tables[ds.TableKey]
			if ts.DemoRowsSeeded > 0 {
				continue
			}
			count, err := api.CountRecords(ts.BasicDataID, ts.SchemaID, ts.Version)
			if err != nil {
				return fail(fmt.Errorf("count records on table %q: %w", ds.TableKey, err))
			}
			if count > 0 {
				continue // Table already has data; never overwrite or mix sample rows.
			}
			filePath, err := ResolveSafeFile(loaded.ContentDir, ds.File)
			if err != nil {
				return fail(err)
			}
			raw, err := os.ReadFile(filePath)
			if err != nil {
				return fail(fmt.Errorf("read demo dataset %s: %w", ds.File, err))
			}
			var srcRows []map[string]interface{}
			if err := json.Unmarshal(raw, &srcRows); err != nil {
				return fail(fmt.Errorf("parse demo dataset %s: %w", ds.File, err))
			}
			mappedRows := make([]map[string]interface{}, 0, len(srcRows))
			for rIdx, row := range srcRows {
				pkVal, ok := row[ts.PrimaryKey].(string)
				if !ok || !strings.HasPrefix(pkVal, pkPrefix) {
					return fail(fmt.Errorf("demo dataset %s row %d primary key must start with %q", ds.File, rIdx, pkPrefix))
				}
				mapped := make(map[string]interface{}, len(row))
				for key, val := range row {
					colID, ok := ts.KeyToID[key]
					if !ok {
						return fail(fmt.Errorf("demo dataset %s row %d column key %q not in table %q schema", ds.File, rIdx, key, ds.TableKey))
					}
					mapped[colID] = val
				}
				mappedRows = append(mappedRows, mapped)
			}
			for start := 0; start < len(mappedRows); start += demoBatchSize {
				end := start + demoBatchSize
				if end > len(mappedRows) {
					end = len(mappedRows)
				}
				if err := api.BatchCreateRecords(ts.BasicDataID, ts.SchemaID, ts.Version, mappedRows[start:end]); err != nil {
					return fail(fmt.Errorf("seed demo data on table %q: %w", ds.TableKey, err))
				}
			}
			afterCount, err := api.CountRecords(ts.BasicDataID, ts.SchemaID, ts.Version)
			if err != nil {
				return fail(fmt.Errorf("verify demo row count on table %q: %w", ds.TableKey, err))
			}
			if afterCount < len(mappedRows) {
				return fail(fmt.Errorf("demo data verification mismatch on table %q: got %d rows, expected >= %d", ds.TableKey, afterCount, len(mappedRows)))
			}
			ts.DemoRowsSeeded = len(mappedRows)
			st.Resources.Tables[ds.TableKey] = ts
			result.SeededRows += len(mappedRows)
			if err := SaveStateAtomic(statePath, st); err != nil {
				return fail(err)
			}
		}
	}

	st.Status = StatusVerified
	st.AppendHistory("install", "ok", fmt.Sprintf("folders=%d tables=%d views=%d pages=%d seeded=%d skipped=%d",
		result.CreatedFolders, result.CreatedTables, result.CreatedViews, result.CreatedPages, result.SeededRows, result.SkippedVerified))
	if err := SaveStateAtomic(statePath, st); err != nil {
		return nil, err
	}

	result.OK = true
	result.Status = st.Status
	return result, nil
}

func topoSortFolders(folders []FolderSpec) ([]FolderSpec, error) {
	byKey := make(map[string]FolderSpec, len(folders))
	for _, f := range folders {
		byKey[f.Key] = f
	}
	visited := make(map[string]int, len(folders)) // 0=unvisited, 1=visiting, 2=done
	out := make([]FolderSpec, 0, len(folders))
	var visit func(k string) error
	visit = func(k string) error {
		switch visited[k] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("folder cycle detected at %q", k)
		}
		visited[k] = 1
		f := byKey[k]
		if f.ParentKey != nil && *f.ParentKey != "" {
			if err := visit(*f.ParentKey); err != nil {
				return err
			}
		}
		visited[k] = 2
		out = append(out, f)
		return nil
	}
	for _, f := range folders {
		if err := visit(f.Key); err != nil {
			return nil, err
		}
	}
	return out, nil
}
