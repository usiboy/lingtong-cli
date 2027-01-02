// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import "fmt"

// DriftItem describes a single difference detected between local state and live tenant resources.
type DriftItem struct {
	Kind    string `json:"kind"`
	Key     string `json:"key"`
	Issue   string `json:"issue"`
	Details string `json:"details"`
}

// StatusReport summarizes local installation state and optional remote drift verification.
type StatusReport struct {
	InstallationKey string      `json:"installationKey"`
	InstanceSlug    string      `json:"instanceSlug"`
	AppID           int         `json:"appId"`
	TemplateKey     string      `json:"templateKey"`
	TemplateVersion string      `json:"templateVersion"`
	Status          string      `json:"status"`
	VerifiedRemote  bool        `json:"verifiedRemote"`
	InSync          bool        `json:"inSync"`
	Drifts          []DriftItem `json:"drifts"`
	FolderCount     int         `json:"folderCount"`
	TableCount      int         `json:"tableCount"`
	ViewCount       int         `json:"viewCount"`
	PageCount       int         `json:"pageCount"`
}

// CheckStatus reads the local state ledger and optionally compares against remote resources.
func CheckStatus(api LingtongAPI, stateFile string, verifyRemote bool) (*StatusReport, error) {
	st, err := LoadState(stateFile)
	if err != nil {
		return nil, err
	}
	report := &StatusReport{
		InstallationKey: st.InstallationKey,
		InstanceSlug:    st.InstanceSlug,
		AppID:           st.AppID,
		TemplateKey:     st.Template.Key,
		TemplateVersion: st.Template.Version,
		Status:          st.Status,
		VerifiedRemote:  verifyRemote,
		InSync:          true,
		Drifts:          []DriftItem{},
		FolderCount:     len(st.Resources.Folders),
		TableCount:      len(st.Resources.Tables),
		ViewCount:       len(st.Resources.Views),
		PageCount:       len(st.Resources.Pages),
	}
	if !verifyRemote {
		return report, nil
	}

	resources, err := api.ListAppResources(st.AppID)
	if err != nil {
		return nil, fmt.Errorf("list remote resources: %w", err)
	}
	remoteFolders := map[int]bool{}
	remotePages := map[int]bool{}
	for _, r := range resources {
		if r.ResourceType == "folder" {
			remoteFolders[r.ID] = true
		} else if r.ResourceType == "page" {
			remotePages[r.ID] = true
		}
	}
	tables, err := api.ListTables(st.AppID)
	if err != nil {
		return nil, fmt.Errorf("list remote tables: %w", err)
	}
	remoteTables := map[int]bool{}
	for _, t := range tables {
		remoteTables[t.ID] = true
	}

	for key, fs := range st.Resources.Folders {
		if fs.FolderID > 0 && !remoteFolders[fs.FolderID] {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "folder", Key: key, Issue: "missing_remote", Details: fmt.Sprintf("folderId=%d not found", fs.FolderID)})
		}
	}

	for key, ts := range st.Resources.Tables {
		if ts.BasicDataID <= 0 || !remoteTables[ts.BasicDataID] {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "table", Key: key, Issue: "missing_remote", Details: fmt.Sprintf("basicDataId=%d not found", ts.BasicDataID)})
			continue
		}
		snap, err := api.GetSchema(ts.BasicDataID)
		if err != nil {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "table", Key: key, Issue: "schema_read_error", Details: err.Error()})
			continue
		}
		if ts.Version > 0 && snap.Version != ts.Version {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "table", Key: key, Issue: "schema_version_drift", Details: fmt.Sprintf("state=%d remote=%d", ts.Version, snap.Version)})
		}
		for colKey := range ts.KeyToID {
			if _, ok := snap.KeyToID[colKey]; !ok {
				report.Drifts = append(report.Drifts, DriftItem{Kind: "table", Key: key, Issue: "column_missing", Details: fmt.Sprintf("column key %q missing remotely", colKey)})
			}
		}
		for colKey := range snap.KeyToID {
			if _, ok := ts.KeyToID[colKey]; !ok {
				report.Drifts = append(report.Drifts, DriftItem{Kind: "table", Key: key, Issue: "column_added", Details: fmt.Sprintf("column key %q added remotely", colKey)})
			}
		}
	}

	viewsCache := map[int][]ViewInfo{}
	for key, vs := range st.Resources.Views {
		ts, ok := st.Resources.Tables[vs.TableKey]
		if !ok || ts.SchemaID <= 0 {
			continue
		}
		views, cached := viewsCache[ts.SchemaID]
		if !cached {
			views, err = api.ListViews(ts.SchemaID)
			if err != nil {
				report.Drifts = append(report.Drifts, DriftItem{Kind: "view", Key: key, Issue: "view_list_error", Details: err.Error()})
				continue
			}
			viewsCache[ts.SchemaID] = views
		}
		found := false
		for _, v := range views {
			if v.ID == vs.ViewID {
				found = true
				break
			}
		}
		if vs.ViewID > 0 && !found {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "view", Key: key, Issue: "missing_remote", Details: fmt.Sprintf("viewId=%d not found", vs.ViewID)})
		}
	}

	for key, ps := range st.Resources.Pages {
		if ps.PageID <= 0 || !remotePages[ps.PageID] {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "page", Key: key, Issue: "missing_remote", Details: fmt.Sprintf("pageId=%d not found", ps.PageID)})
			continue
		}
		meta, err := api.GetPage(ps.PageID)
		if err != nil {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "page", Key: key, Issue: "page_read_error", Details: err.Error()})
			continue
		}
		if meta.DraftVersionNo != ps.DraftVersionNo {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "page", Key: key, Issue: "draft_version_drift", Details: fmt.Sprintf("state=%d remote=%d", ps.DraftVersionNo, meta.DraftVersionNo)})
		}
		if meta.PublishedVersionNo != ps.PublishedVersionNo {
			report.Drifts = append(report.Drifts, DriftItem{Kind: "page", Key: key, Issue: "published_version_drift", Details: fmt.Sprintf("state=%d remote=%d", ps.PublishedVersionNo, meta.PublishedVersionNo)})
		}
		if ps.RenderedSHA256 != "" && meta.DraftVersionNo > 0 {
			src, err := api.GetPageDraftSource(ps.PageID)
			if err == nil && SHA256Hex(src.HTMLContent) != ps.RenderedSHA256 {
				report.Drifts = append(report.Drifts, DriftItem{Kind: "page", Key: key, Issue: "draft_html_drift", Details: "remote draft HTML SHA-256 differs from installed snapshot"})
			}
		}
	}

	report.InSync = len(report.Drifts) == 0
	return report, nil
}
