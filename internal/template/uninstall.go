// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"fmt"
	"strings"
)

// UninstallOptions configures safe template cleanup or demo-data purging.
type UninstallOptions struct {
	StateFile        string
	CleanupPagesOnly bool
	PurgeDemo        bool
	PurgeTables      bool
	PKPrefix         string
}

// UninstallResult summarizes what was removed and what was protected.
type UninstallResult struct {
	OK              bool     `json:"ok"`
	DeletedPages    int      `json:"deletedPages"`
	DeletedViews    int      `json:"deletedViews"`
	DeletedFolders  int      `json:"deletedFolders"`
	DeletedDemoRows int      `json:"deletedDemoRows"`
	DeletedTables   int      `json:"deletedTables"`
	ProtectedTables []string `json:"protectedTables"`
	SkippedNonEmpty []string `json:"skippedNonEmptyFolders"`
}

// PurgeDemo removes ONLY rows whose business primary key strictly starts with prefix (default: "sample::").
func PurgeDemo(api LingtongAPI, stateFile string, pkPrefix string) (*UninstallResult, error) {
	if strings.TrimSpace(pkPrefix) == "" {
		pkPrefix = DefaultPKPrefix
	}
	st, err := LoadState(stateFile)
	if err != nil {
		return nil, err
	}
	res := &UninstallResult{
		OK:              true,
		ProtectedTables: []string{},
		SkippedNonEmpty: []string{},
	}
	deletedTotal, err := purgeDemoFromState(api, st, pkPrefix)
	if err != nil {
		return nil, err
	}
	res.DeletedDemoRows = deletedTotal
	st.AppendHistory("purge-demo", "ok", fmt.Sprintf("deleted=%d prefix=%s", deletedTotal, pkPrefix))
	if err := SaveStateAtomic(stateFile, st); err != nil {
		return nil, err
	}
	return res, nil
}

// ExecuteUninstall performs safe cleanup. Tables are NEVER deleted unless PurgeTables is explicitly true.
func ExecuteUninstall(api LingtongAPI, opts UninstallOptions) (*UninstallResult, error) {
	pkPrefix := opts.PKPrefix
	if strings.TrimSpace(pkPrefix) == "" {
		pkPrefix = DefaultPKPrefix
	}
	st, err := LoadState(opts.StateFile)
	if err != nil {
		return nil, err
	}
	res := &UninstallResult{
		ProtectedTables: []string{},
		SkippedNonEmpty: []string{},
	}

	if opts.PurgeDemo {
		n, err := purgeDemoFromState(api, st, pkPrefix)
		if err != nil {
			return nil, err
		}
		res.DeletedDemoRows = n
	}

	// Delete pages.
	for key, ps := range st.Resources.Pages {
		if ps.PageID > 0 {
			if err := api.DeletePage(ps.PageID); err != nil {
				return res, fmt.Errorf("delete page %q (pageId=%d): %w", key, ps.PageID, err)
			}
			res.DeletedPages++
		}
		delete(st.Resources.Pages, key)
	}

	// Delete views (unless strictly pages-only).
	if !opts.CleanupPagesOnly {
		for key, vs := range st.Resources.Views {
			if vs.ViewID > 0 {
				if err := api.DeleteView(vs.ViewID); err != nil {
					return res, fmt.Errorf("delete view %q (viewId=%d): %w", key, vs.ViewID, err)
				}
				res.DeletedViews++
			}
			delete(st.Resources.Views, key)
		}
	}

	// Tables: protected by default; only delete when explicitly requested via --purge-tables.
	for key, ts := range st.Resources.Tables {
		if opts.PurgeTables && !opts.CleanupPagesOnly {
			if ts.BasicDataID > 0 {
				if err := api.DeleteTable(ts.BasicDataID); err != nil {
					return res, fmt.Errorf("delete table %q (basicDataId=%d): %w", key, ts.BasicDataID, err)
				}
				res.DeletedTables++
			}
			delete(st.Resources.Tables, key)
		} else {
			res.ProtectedTables = append(res.ProtectedTables, key)
		}
	}

	// Delete managed folders only if empty remotely (check parentFolderId children).
	if !opts.CleanupPagesOnly && len(st.Resources.Folders) > 0 {
		resources, err := api.ListAppResources(st.AppID)
		if err != nil {
			return res, fmt.Errorf("list app resources for empty folder check: %w", err)
		}
		childCount := map[int]int{}
		for _, r := range resources {
			if r.ParentFolderID != nil {
				childCount[*r.ParentFolderID]++
			}
		}
		for key, fs := range st.Resources.Folders {
			if fs.FolderID <= 0 {
				delete(st.Resources.Folders, key)
				continue
			}
			if childCount[fs.FolderID] > 0 {
				res.SkippedNonEmpty = append(res.SkippedNonEmpty, key)
				continue
			}
			if err := api.DeleteFolder(fs.FolderID); err != nil {
				return res, fmt.Errorf("delete empty folder %q (folderId=%d): %w", key, fs.FolderID, err)
			}
			res.DeletedFolders++
			delete(st.Resources.Folders, key)
		}
	}

	st.AppendHistory("uninstall", "ok", fmt.Sprintf("pages=%d views=%d folders=%d tables=%d demoRows=%d protectedTables=%d",
		res.DeletedPages, res.DeletedViews, res.DeletedFolders, res.DeletedTables, res.DeletedDemoRows, len(res.ProtectedTables)))
	if len(st.Resources.Pages) == 0 && len(st.Resources.Tables) == 0 && len(st.Resources.Views) == 0 && len(st.Resources.Folders) == 0 {
		st.Status = "UNINSTALLED"
	}
	if err := SaveStateAtomic(opts.StateFile, st); err != nil {
		return res, err
	}
	res.OK = true
	return res, nil
}

var demoQueryPageSize = 200

func purgeDemoFromState(api LingtongAPI, st *InstallationState, pkPrefix string) (int, error) {
	if !strings.HasSuffix(pkPrefix, "::") {
		return 0, fmt.Errorf("refusing unsafe demo primary key prefix %q (must end with \"::\")", pkPrefix)
	}
	totalDeleted := 0
	for key, ts := range st.Resources.Tables {
		if ts.BasicDataID <= 0 || ts.SchemaID <= 0 || ts.PrimaryKey == "" {
			continue
		}
		pkColID := ts.KeyToID[ts.PrimaryKey]
		if pkColID == "" {
			continue
		}
		var idsToDelete []int64
		pageSize := demoQueryPageSize
		if pageSize <= 0 {
			pageSize = 200
		}
		for page := 1; page <= 20; page++ {
			rows, total, err := api.QueryRecords(ts.BasicDataID, page, pageSize)
			if err != nil {
				return totalDeleted, fmt.Errorf("query rows for demo purge on table %q: %w", key, err)
			}
			for _, row := range rows {
				rawPK, ok := row.Data[pkColID].(string)
				if ok && strings.HasPrefix(rawPK, pkPrefix) {
					idsToDelete = append(idsToDelete, row.ID)
				}
			}
			if len(rows) == 0 {
				break
			}
			if total > 0 {
				if page*pageSize >= total {
					break
				}
			} else if len(rows) < pageSize {
				break
			}
		}
		for start := 0; start < len(idsToDelete); start += demoBatchSize {
			end := start + demoBatchSize
			if end > len(idsToDelete) {
				end = len(idsToDelete)
			}
			if err := api.BatchDeleteRecords(ts.SchemaID, idsToDelete[start:end]); err != nil {
				return totalDeleted, fmt.Errorf("delete demo rows on table %q: %w", key, err)
			}
		}
		totalDeleted += len(idsToDelete)
		if ts.DemoRowsSeeded > 0 {
			remaining := ts.DemoRowsSeeded - len(idsToDelete)
			if remaining < 0 {
				remaining = 0
			}
			ts.DemoRowsSeeded = remaining
			st.Resources.Tables[key] = ts
		}
	}
	return totalDeleted, nil
}
