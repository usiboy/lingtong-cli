// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/lingtong/cli/internal/client"
)

// ResourceItem mirrors GET /app/resource/list elements.
type ResourceItem struct {
	ID             int    `json:"id"`
	AppID          int    `json:"appId"`
	Name           string `json:"name"`
	Icon           string `json:"icon"`
	ResourceType   string `json:"resourceType"`
	ParentFolderID *int   `json:"parentFolderId"`
	SortNum        int    `json:"sortNum"`
}

// TableInfo mirrors GET /basicdata/list elements.
type TableInfo struct {
	ID    int    `json:"id"`
	AppID int    `json:"appId"`
	Name  string `json:"name"`
}

// SchemaSnapshot holds read-back schema metadata from GET /basicdata/schema/get.
type SchemaSnapshot struct {
	SchemaID int
	Version  int
	Columns  []ColumnDef
	KeyToID  map[string]string
	IDToKey  map[string]string
}

// ViewInfo mirrors GET /tableView/list elements.
type ViewInfo struct {
	ID       int    `json:"id"`
	SchemaID int    `json:"schemaId"`
	Name     string `json:"name"`
	Type     string `json:"type"`
}

// PageMeta mirrors GET /page/get result.
type PageMeta struct {
	ID                 int    `json:"id"`
	AppID              int    `json:"appId"`
	Name               string `json:"name"`
	DraftVersionNo     int    `json:"draftVersionNo"`
	Published          bool   `json:"published"`
	PublishedVersionNo int    `json:"publishedVersionNo"`
}

// PageDraftSource mirrors GET /page/draft/source and POST /page/draft/save results.
type PageDraftSource struct {
	PageID      int
	VersionID   int
	VersionNo   int
	HTMLContent string
}

// SortItem mirrors POST /app/resource/sort/update items.
type SortItem struct {
	ResourceType   string `json:"resourceType"`
	ResourceID     int    `json:"resourceId"`
	ParentFolderID *int   `json:"parentFolderId"`
	SortNum        int    `json:"sortNum"`
}

// RecordRow mirrors a row returned by POST /basicdata/record/listNew.
type RecordRow struct {
	ID   int64                  `json:"id"`
	Data map[string]interface{} `json:"data"`
}

// LingtongAPI defines the minimal tenant operations needed by the installer.
// By design, PublishPage is NOT part of this interface so template install can never publish pages.
type LingtongAPI interface {
	GetMultiTableAppID() (int, error)
	ListAppResources(appID int) ([]ResourceItem, error)
	ListTables(appID int) ([]TableInfo, error)
	CreateFolder(appID int, name string, parentFolderID *int, icon string) (int, error)
	DeleteFolder(folderID int) error
	CreateTable(appID int, name string, source, tableType, openHighMode, openConnector int) (int, error)
	SaveSchema(basicDataID int, columns []ColumnDef) error
	GetSchema(basicDataID int) (*SchemaSnapshot, error)
	DeleteTable(basicDataID int) error
	SaveView(schemaID int, name, viewType, groupColumnID string, groupAsc bool) (int, error)
	ListViews(schemaID int) ([]ViewInfo, error)
	DeleteView(viewID int) error
	CreatePage(appID int, name string, parentFolderID *int, icon string) (int, error)
	GetPage(pageID int) (*PageMeta, error)
	GetPageDraftSource(pageID int) (*PageDraftSource, error)
	SavePageDraft(pageID int, baseVersionNo int, htmlContent string) (*PageDraftSource, error)
	DeletePage(pageID int) error
	UpdateResourceSort(appID int, items []SortItem) error
	CountRecords(basicDataID, schemaID, version int) (int, error)
	BatchCreateRecords(basicDataID, schemaID, version int, rows []map[string]interface{}) error
	QueryRecords(basicDataID, page, pageSize int) ([]RecordRow, int, error)
	BatchDeleteRecords(schemaID int, ids []int64) error
}

// ClientAPI implements LingtongAPI over *client.Client (using /gw/ai/proxy).
type ClientAPI struct {
	client *client.Client
}

// NewClientAPI wraps a Lingtong HTTP client.
func NewClientAPI(c *client.Client) *ClientAPI {
	return &ClientAPI{client: c}
}

func unwrapEnvelope(raw []byte, op string) (interface{}, error) {
	var env map[string]interface{}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON response: %w", op, err)
	}
	if ok, exists := env["success"].(bool); exists && !ok {
		msg, _ := env["msg"].(string)
		if strings.TrimSpace(msg) == "" {
			msg, _ = env["message"].(string)
		}
		if strings.TrimSpace(msg) == "" {
			msg = "success is false"
		}
		return nil, fmt.Errorf("%s failed: %s", op, msg)
	}
	return env["result"], nil
}

func intFromAny(v interface{}) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		if err != nil {
			return 0, false
		}
		return i, true
	default:
		return 0, false
	}
}

func strictIntFromJSON(v interface{}) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func idString(v interface{}) string {
	switch t := v.(type) {
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case string:
		return strings.TrimSpace(t)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func (a *ClientAPI) GetMultiTableAppID() (int, error) {
	raw, err := a.client.Get("/application/km/multi-table/id", nil)
	if err != nil {
		return 0, err
	}
	res, err := unwrapEnvelope(raw, "GET /application/km/multi-table/id")
	if err != nil {
		return 0, err
	}
	id, ok := intFromAny(res)
	if !ok || id <= 0 {
		return 0, fmt.Errorf("invalid appId in /application/km/multi-table/id response")
	}
	return id, nil
}

func (a *ClientAPI) ListAppResources(appID int) ([]ResourceItem, error) {
	raw, err := a.client.Get("/app/resource/list", map[string]interface{}{"appId": appID})
	if err != nil {
		return nil, err
	}
	res, err := unwrapEnvelope(raw, "GET /app/resource/list")
	if err != nil {
		return nil, err
	}
	if res == nil {
		return []ResourceItem{}, nil
	}
	b, _ := json.Marshal(res)
	var items []ResourceItem
	if err := json.Unmarshal(b, &items); err != nil {
		return nil, fmt.Errorf("parse /app/resource/list: %w", err)
	}
	return items, nil
}

var listTablesPageSize = 100

const listTablesMaxPages = 50

// ListTables retrieves all tables for an application via GET /basicdata/list.
// We intentionally keep /basicdata/list rather than /basicdata/allList because
// /basicdata/allList filters open=1 and would under-count closed tables against
// tenant table quotas. Supports both DataPager ({pageNum,pageSize,total,data})
// and legacy bare JSON array responses.
func (a *ClientAPI) ListTables(appID int) ([]TableInfo, error) {
	pageSize := listTablesPageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	seen := make(map[int]struct{})
	all := make([]TableInfo, 0)
	for page := 1; page <= listTablesMaxPages; page++ {
		params := map[string]interface{}{
			"pageNum":  page,
			"pageSize": pageSize,
		}
		if appID > 0 {
			params["appId"] = appID
		}
		raw, err := a.client.Get("/basicdata/list", params)
		if err != nil {
			return nil, err
		}
		res, err := unwrapEnvelope(raw, "GET /basicdata/list")
		if err != nil {
			return nil, err
		}
		if res == nil {
			break
		}
		pageItems, total, isPager, err := parseTableListResponse(res)
		if err != nil {
			return nil, err
		}
		for _, item := range pageItems {
			if item.ID > 0 {
				if _, dup := seen[item.ID]; dup {
					continue
				}
				seen[item.ID] = struct{}{}
			}
			all = append(all, item)
		}
		if !isPager || len(pageItems) == 0 {
			break
		}
		if total > 0 {
			if page*pageSize >= total || len(all) >= total {
				break
			}
		} else if len(pageItems) < pageSize {
			break
		}
	}
	return all, nil
}

func parseTableListResponse(res interface{}) ([]TableInfo, int, bool, error) {
	switch v := res.(type) {
	case []interface{}:
		b, _ := json.Marshal(v)
		var items []TableInfo
		if err := json.Unmarshal(b, &items); err != nil {
			return nil, 0, false, fmt.Errorf("parse /basicdata/list: %w", err)
		}
		return items, len(items), false, nil
	case map[string]interface{}:
		total, _ := intFromAny(v["total"])
		listRaw := v["data"]
		if listRaw == nil {
			listRaw = v["list"]
		}
		if listRaw == nil {
			listRaw = v["records"]
		}
		if listRaw == nil {
			return []TableInfo{}, total, true, nil
		}
		b, _ := json.Marshal(listRaw)
		var items []TableInfo
		if err := json.Unmarshal(b, &items); err != nil {
			return nil, 0, true, fmt.Errorf("parse /basicdata/list: %w", err)
		}
		return items, total, true, nil
	default:
		return nil, 0, false, fmt.Errorf("parse /basicdata/list: unexpected result type %T", res)
	}
}

func (a *ClientAPI) CreateFolder(appID int, name string, parentFolderID *int, icon string) (int, error) {
	if icon == "" {
		icon = "i-folder"
	}
	body := map[string]interface{}{
		"appId":          appID,
		"name":           name,
		"parentFolderId": parentFolderID,
		"icon":           icon,
	}
	raw, err := a.client.Post("/app/resource/folder/create", body)
	if err != nil {
		return 0, err
	}
	res, err := unwrapEnvelope(raw, "POST /app/resource/folder/create")
	if err != nil {
		return 0, err
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		return 0, fmt.Errorf("unexpected /app/resource/folder/create result")
	}
	id, ok := intFromAny(m["id"])
	if !ok || id <= 0 {
		return 0, fmt.Errorf("missing folder id from /app/resource/folder/create")
	}
	return id, nil
}

func (a *ClientAPI) DeleteFolder(folderID int) error {
	raw, err := a.client.Post("/app/resource/folder/delete", map[string]interface{}{"id": folderID})
	if err != nil {
		return err
	}
	_, err = unwrapEnvelope(raw, "POST /app/resource/folder/delete")
	return err
}

func (a *ClientAPI) CreateTable(appID int, name string, source, tableType, openHighMode, openConnector int) (int, error) {
	if source == 0 {
		source = 1
	}
	if tableType == 0 {
		tableType = 1
	}
	body := map[string]interface{}{
		"appId":         appID,
		"name":          name,
		"source":        source,
		"type":          tableType,
		"openHighMode":  openHighMode,
		"openConnector": openConnector,
	}
	raw, err := a.client.Post("/basicdata/save", body)
	if err != nil {
		return 0, err
	}
	res, err := unwrapEnvelope(raw, "POST /basicdata/save")
	if err != nil {
		return 0, err
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		return 0, fmt.Errorf("unexpected /basicdata/save result")
	}
	id, ok := intFromAny(m["id"])
	if !ok || id <= 0 {
		return 0, fmt.Errorf("missing table id from /basicdata/save")
	}
	return id, nil
}

// SaveSchema mirrors cmd/table/table.go column visibility defaults so columns are visible by default.
func (a *ClientAPI) SaveSchema(basicDataID int, columns []ColumnDef) error {
	payloadCols := make([]map[string]interface{}, 0, len(columns))
	for i, col := range columns {
		m := map[string]interface{}{}
		for k, v := range col.Extra {
			m[k] = v
		}
		m["key"] = col.Key
		m["title"] = col.Title
		m["type"] = col.Type
		if _, hasID := m["id"]; !hasID {
			m["id"] = i + 1
		}
		if _, hasPK := m["primaryKey"]; !hasPK {
			m["primaryKey"] = col.PrimaryKey
		}
		if _, hasShow := m["show"]; !hasShow {
			m["show"] = true
		}
		if _, hasWidth := m["width"]; !hasWidth {
			m["width"] = 200
		}
		if _, hasAlign := m["align"]; !hasAlign {
			m["align"] = "left"
		}
		if _, hasFixed := m["fixed"]; !hasFixed {
			m["fixed"] = "left"
		}
		if _, hasDesc := m["description"]; !hasDesc {
			m["description"] = ""
		}
		if _, hasNumFmt := m["numberFormat"]; !hasNumFmt {
			m["numberFormat"] = "1000"
		}
		if _, hasDateFmt := m["dateFormat"]; !hasDateFmt {
			m["dateFormat"] = "YYYY-MM-DD"
		}
		if _, hasFunc := m["function"]; !hasFunc {
			m["function"] = ""
		}
		if _, hasFuncType := m["functionFieldType"]; !hasFuncType {
			m["functionFieldType"] = "normal"
		}
		if _, hasKeyDis := m["keyDisabled"]; !hasKeyDis {
			m["keyDisabled"] = false
		}
		if _, hasTypeDis := m["typeDisabled"]; !hasTypeDis {
			m["typeDisabled"] = true
		}
		if _, hasDataDis := m["dataDisabled"]; !hasDataDis {
			m["dataDisabled"] = false
		}
		payloadCols = append(payloadCols, m)
	}
	raw, err := a.client.Post("/basicdata/schema/save", map[string]interface{}{
		"basicDataId":   basicDataID,
		"columnsSchema": payloadCols,
	})
	if err != nil {
		return err
	}
	_, err = unwrapEnvelope(raw, "POST /basicdata/schema/save")
	return err
}

func (a *ClientAPI) GetSchema(basicDataID int) (*SchemaSnapshot, error) {
	raw, err := a.client.Get("/basicdata/schema/get", map[string]interface{}{
		"businessId":   basicDataID,
		"businessType": 2,
	})
	if err != nil {
		return nil, err
	}
	res, err := unwrapEnvelope(raw, "GET /basicdata/schema/get")
	if err != nil {
		return nil, err
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected /basicdata/schema/get result")
	}
	schemaID, ok := intFromAny(m["id"])
	if !ok || schemaID <= 0 {
		return nil, fmt.Errorf("missing schemaId from /basicdata/schema/get")
	}
	version, _ := intFromAny(m["version"])
	if version <= 0 {
		version = 1
	}
	snap := &SchemaSnapshot{
		SchemaID: schemaID,
		Version:  version,
		KeyToID:  map[string]string{},
		IDToKey:  map[string]string{},
	}
	if rawCols, exists := m["columnsSchema"]; exists && rawCols != nil {
		b, _ := json.Marshal(rawCols)
		_ = json.Unmarshal(b, &snap.Columns)
		for _, c := range snap.Columns {
			cid := idString(c.ID)
			if c.Key != "" && cid != "" && cid != "<nil>" {
				snap.KeyToID[c.Key] = cid
				snap.IDToKey[cid] = c.Key
			}
		}
	}
	return snap, nil
}

func (a *ClientAPI) DeleteTable(basicDataID int) error {
	raw, err := a.client.Get("/basicdata/delete", map[string]interface{}{"id": basicDataID})
	if err != nil {
		return err
	}
	_, err = unwrapEnvelope(raw, "GET /basicdata/delete")
	return err
}

func (a *ClientAPI) SaveView(schemaID int, name, viewType, groupColumnID string, groupAsc bool) (int, error) {
	if viewType == "" {
		viewType = "basic"
	}
	body := map[string]interface{}{
		"schemaId": schemaID,
		"name":     name,
		"type":     viewType,
	}
	if groupColumnID != "" {
		body["groupMetadata"] = map[string]interface{}{
			"columnId": groupColumnID,
			"asc":      groupAsc,
		}
	}
	raw, err := a.client.Post("/tableView/save", body)
	if err != nil {
		return 0, err
	}
	res, err := unwrapEnvelope(raw, "POST /tableView/save")
	if err != nil {
		return 0, err
	}
	if id, ok := intFromAny(res); ok && id > 0 {
		return id, nil
	}
	if m, ok := res.(map[string]interface{}); ok {
		if id, ok := intFromAny(m["id"]); ok && id > 0 {
			return id, nil
		}
	}
	return 0, nil
}

func (a *ClientAPI) ListViews(schemaID int) ([]ViewInfo, error) {
	raw, err := a.client.Get("/tableView/list", map[string]interface{}{"schemaId": schemaID})
	if err != nil {
		return nil, err
	}
	res, err := unwrapEnvelope(raw, "GET /tableView/list")
	if err != nil {
		return nil, err
	}
	if res == nil {
		return []ViewInfo{}, nil
	}
	b, _ := json.Marshal(res)
	var views []ViewInfo
	if err := json.Unmarshal(b, &views); err != nil {
		return nil, fmt.Errorf("parse /tableView/list: %w", err)
	}
	return views, nil
}

func (a *ClientAPI) DeleteView(viewID int) error {
	raw, err := a.client.Get("/tableView/delete", map[string]interface{}{"id": viewID})
	if err != nil {
		return err
	}
	_, err = unwrapEnvelope(raw, "GET /tableView/delete")
	return err
}

func (a *ClientAPI) CreatePage(appID int, name string, parentFolderID *int, icon string) (int, error) {
	if icon == "" {
		icon = "i-page"
	}
	raw, err := a.client.Post("/page/create", map[string]interface{}{
		"appId":          appID,
		"name":           name,
		"parentFolderId": parentFolderID,
		"icon":           icon,
	})
	if err != nil {
		return 0, err
	}
	res, err := unwrapEnvelope(raw, "POST /page/create")
	if err != nil {
		return 0, err
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		return 0, fmt.Errorf("unexpected /page/create result")
	}
	id, ok := intFromAny(m["id"])
	if !ok || id <= 0 {
		return 0, fmt.Errorf("missing page id from /page/create")
	}
	return id, nil
}

func (a *ClientAPI) GetPage(pageID int) (*PageMeta, error) {
	raw, err := a.client.Get("/page/get", map[string]interface{}{"id": pageID})
	if err != nil {
		return nil, err
	}
	res, err := unwrapEnvelope(raw, "GET /page/get")
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(res)
	var meta PageMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, fmt.Errorf("parse /page/get: %w", err)
	}
	return &meta, nil
}

func (a *ClientAPI) GetPageDraftSource(pageID int) (*PageDraftSource, error) {
	raw, err := a.client.Get("/page/draft/source", map[string]interface{}{"pageId": pageID})
	if err != nil {
		return nil, err
	}
	return parsePageDraftResult(raw, "GET /page/draft/source")
}

func (a *ClientAPI) SavePageDraft(pageID int, baseVersionNo int, htmlContent string) (*PageDraftSource, error) {
	raw, err := a.client.Post("/page/draft/save", map[string]interface{}{
		"pageId":        pageID,
		"baseVersionNo": baseVersionNo,
		"htmlContent":   htmlContent,
	})
	if err != nil {
		return nil, err
	}
	return parsePageDraftResult(raw, "POST /page/draft/save")
}

func parsePageDraftResult(raw []byte, op string) (*PageDraftSource, error) {
	res, err := unwrapEnvelope(raw, op)
	if err != nil {
		return nil, err
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("%s: unexpected result object", op)
	}
	pid, ok := strictIntFromJSON(m["pageId"])
	if !ok {
		return nil, fmt.Errorf("%s: pageId must be an integer", op)
	}
	vno, ok := strictIntFromJSON(m["versionNo"])
	if !ok {
		return nil, fmt.Errorf("%s: versionNo must be an integer (booleans rejected)", op)
	}
	vid, _ := strictIntFromJSON(m["versionId"])
	html, _ := m["htmlContent"].(string)
	return &PageDraftSource{
		PageID:      pid,
		VersionID:   vid,
		VersionNo:   vno,
		HTMLContent: html,
	}, nil
}

func (a *ClientAPI) DeletePage(pageID int) error {
	raw, err := a.client.Post("/page/delete", map[string]interface{}{"id": pageID})
	if err != nil {
		return err
	}
	_, err = unwrapEnvelope(raw, "POST /page/delete")
	return err
}

func (a *ClientAPI) UpdateResourceSort(appID int, items []SortItem) error {
	if len(items) == 0 {
		return nil
	}
	raw, err := a.client.Post("/app/resource/sort/update", map[string]interface{}{
		"appId": appID,
		"items": items,
	})
	if err != nil {
		return err
	}
	_, err = unwrapEnvelope(raw, "POST /app/resource/sort/update")
	return err
}

func (a *ClientAPI) CountRecords(basicDataID, schemaID, version int) (int, error) {
	raw, err := a.client.Get("/basicdata/record/count", map[string]interface{}{
		"basicDataId": basicDataID,
		"schemaId":    schemaID,
		"version":     version,
	})
	if err != nil {
		return 0, err
	}
	res, err := unwrapEnvelope(raw, "GET /basicdata/record/count")
	if err != nil {
		return 0, err
	}
	count, ok := intFromAny(res)
	if !ok {
		return 0, fmt.Errorf("invalid count in /basicdata/record/count response")
	}
	return count, nil
}

func (a *ClientAPI) BatchCreateRecords(basicDataID, schemaID, version int, rows []map[string]interface{}) error {
	if len(rows) == 0 {
		return nil
	}
	payload := make([]map[string]interface{}, 0, len(rows))
	for _, data := range rows {
		rec := map[string]interface{}{
			"basicDataId": basicDataID,
			"schemaId":    schemaID,
			"data":        data,
		}
		if version > 0 {
			rec["version"] = version
		}
		payload = append(payload, rec)
	}
	raw, err := a.client.Post("/basicdata/record/batchSave", payload)
	if err != nil {
		return err
	}
	res, err := unwrapEnvelope(raw, "POST /basicdata/record/batchSave")
	if err != nil {
		return err
	}
	if list, ok := res.([]interface{}); ok && len(list) != len(payload) {
		return fmt.Errorf("POST /basicdata/record/batchSave returned %d records, expected %d", len(list), len(payload))
	}
	return nil
}

func (a *ClientAPI) QueryRecords(basicDataID, page, pageSize int) ([]RecordRow, int, error) {
	raw, err := a.client.Post("/basicdata/record/listNew", map[string]interface{}{
		"basicDataId": basicDataID,
		"pageNum":     page,
		"pageSize":    pageSize,
	})
	if err != nil {
		return nil, 0, err
	}
	res, err := unwrapEnvelope(raw, "POST /basicdata/record/listNew")
	if err != nil {
		return nil, 0, err
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		return []RecordRow{}, 0, nil
	}
	total, _ := intFromAny(m["total"])
	listRaw := m["list"]
	if listRaw == nil {
		listRaw = m["records"]
	}
	if listRaw == nil {
		listRaw = m["data"]
	}
	if listRaw == nil {
		return []RecordRow{}, total, nil
	}
	b, _ := json.Marshal(listRaw)
	var rows []RecordRow
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, 0, fmt.Errorf("parse /basicdata/record/listNew rows: %w", err)
	}
	return rows, total, nil
}

func (a *ClientAPI) BatchDeleteRecords(schemaID int, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	raw, err := a.client.Post("/basicdata/record/batchDelete", map[string]interface{}{
		"schemaId": schemaID,
		"ids":      ids,
	})
	if err != nil {
		return err
	}
	_, err = unwrapEnvelope(raw, "POST /basicdata/record/batchDelete")
	return err
}
