// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	templateKeyRe  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	resourceKeyRe  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)
	semverRe       = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	bindingAliasRe = regexp.MustCompile(`^window\.[A-Za-z_][A-Za-z0-9_]*$`)
)

// ValidationReport is the structured result returned by template validate.
type ValidationReport struct {
	OK              bool              `json:"ok"`
	BlueprintPath   string            `json:"blueprintPath"`
	BlueprintSHA256 string            `json:"blueprintSha256"`
	TemplateKey     string            `json:"templateKey"`
	TemplateVersion string            `json:"templateVersion"`
	FolderCount     int               `json:"folderCount"`
	TableCount      int               `json:"tableCount"`
	ViewCount       int               `json:"viewCount"`
	PageCount       int               `json:"pageCount"`
	DemoRowTotal    int               `json:"demoRowTotal"`
	ResolvedParams  map[string]any    `json:"resolvedParams,omitempty"`
	Issues          []ValidationIssue `json:"issues"`
}

// ValidateDir performs full offline blueprint, schema, placeholder, demo-data, and static security validation.
func ValidateDir(dir, paramsFile string) (*ValidationReport, *LoadedBlueprint, *ResolvedParams, error) {
	loaded, err := LocateBlueprint(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	overrides, err := ReadParamOverrides(paramsFile)
	if err != nil {
		return nil, nil, nil, err
	}
	report, resolved := ValidateLoaded(loaded, overrides)
	return report, loaded, resolved, nil
}

// ValidateLoaded validates a loaded blueprint and optional parameter overrides offline.
func ValidateLoaded(loaded *LoadedBlueprint, overrides map[string]interface{}) (*ValidationReport, *ResolvedParams) {
	bp := loaded.Blueprint
	issues := make([]ValidationIssue, 0)

	if bp.Schema != BlueprintSchemaV1 {
		issues = append(issues, ValidationIssue{
			Code:    "SCHEMA_INVALID",
			Field:   "schema",
			Message: fmt.Sprintf("expected %q, got %q", BlueprintSchemaV1, bp.Schema),
		})
	}
	if !templateKeyRe.MatchString(bp.TemplateKey) {
		issues = append(issues, ValidationIssue{
			Code:    "TEMPLATE_KEY_INVALID",
			Field:   "templateKey",
			Message: fmt.Sprintf("templateKey %q must match ^[a-z0-9]+(-[a-z0-9]+)*$", bp.TemplateKey),
		})
	}
	if !semverRe.MatchString(bp.TemplateVersion) {
		issues = append(issues, ValidationIssue{
			Code:    "TEMPLATE_VERSION_INVALID",
			Field:   "templateVersion",
			Message: fmt.Sprintf("templateVersion %q must be strict SemVer X.Y.Z", bp.TemplateVersion),
		})
	}
	if bp.MinCliVersion != "" && !semverRe.MatchString(bp.MinCliVersion) {
		issues = append(issues, ValidationIssue{
			Code:    "MIN_CLI_VERSION_INVALID",
			Field:   "minCliVersion",
			Message: fmt.Sprintf("minCliVersion %q must be strict SemVer X.Y.Z", bp.MinCliVersion),
		})
	}
	if bp.Target.AppType != "kmMDTable" {
		issues = append(issues, ValidationIssue{
			Code:    "TARGET_APP_TYPE_INVALID",
			Field:   "target.appType",
			Message: fmt.Sprintf("expected \"kmMDTable\", got %q", bp.Target.AppType),
		})
	}
	if bp.Target.PagePublishPolicy != "draft_only" {
		issues = append(issues, ValidationIssue{
			Code:    "PUBLISH_POLICY_FORBIDDEN",
			Field:   "target.pagePublishPolicy",
			Message: fmt.Sprintf("pagePublishPolicy must be \"draft_only\", got %q", bp.Target.PagePublishPolicy),
		})
	}

	if len(bp.Parameters) > MaxParameters {
		issues = append(issues, ValidationIssue{
			Code:    "PARAM_LIMIT_EXCEEDED",
			Field:   "parameters",
			Message: fmt.Sprintf("parameter count %d exceeds limit %d", len(bp.Parameters), MaxParameters),
		})
	}
	declaredParams := make(map[string]ParameterDef, len(bp.Parameters))
	for i, p := range bp.Parameters {
		if !resourceKeyRe.MatchString(p.Key) {
			issues = append(issues, ValidationIssue{
				Code:    "PARAM_KEY_INVALID",
				Field:   fmt.Sprintf("parameters[%d].key", i),
				Message: fmt.Sprintf("invalid parameter key %q", p.Key),
			})
		}
		if _, dup := declaredParams[p.Key]; dup {
			issues = append(issues, ValidationIssue{
				Code:    "PARAM_KEY_DUPLICATE",
				Field:   fmt.Sprintf("parameters[%d].key", i),
				Message: fmt.Sprintf("duplicate parameter key %q", p.Key),
			})
		}
		if p.ValueFormat != "" && p.ValueFormat != "csv_list" {
			issues = append(issues, ValidationIssue{
				Code:    "PARAM_FORMAT_INVALID",
				Field:   fmt.Sprintf("parameters[%d].valueFormat", i),
				Message: fmt.Sprintf("unsupported valueFormat %q (only \"csv_list\" supported)", p.ValueFormat),
			})
		}
		declaredParams[p.Key] = p
	}

	resolved, paramIssues := ResolveParams(bp, overrides)
	issues = append(issues, paramIssues...)

	// Validate folders: uniqueness, parent existence, cycles, depth <= 5.
	folderKeys := make(map[string]FolderSpec, len(bp.Resources.Folders))
	for i, fld := range bp.Resources.Folders {
		if !resourceKeyRe.MatchString(fld.Key) {
			issues = append(issues, ValidationIssue{Code: "FOLDER_KEY_INVALID", Field: fmt.Sprintf("resources.folders[%d].key", i), Message: fmt.Sprintf("invalid folder key %q", fld.Key)})
		}
		if _, dup := folderKeys[fld.Key]; dup {
			issues = append(issues, ValidationIssue{Code: "FOLDER_KEY_DUPLICATE", Field: fmt.Sprintf("resources.folders[%d].key", i), Message: fmt.Sprintf("duplicate folder key %q", fld.Key)})
		}
		if fld.Sort < 0 {
			issues = append(issues, ValidationIssue{Code: "FOLDER_SORT_INVALID", Field: fmt.Sprintf("resources.folders[%d].sort", i), Message: "sort must be >= 0"})
		}
		folderKeys[fld.Key] = fld
		issues = append(issues, validateNamePlaceholders(fmt.Sprintf("resources.folders[%d].name", i), fld.Name, declaredParams)...)
	}
	issues = append(issues, validateFolderHierarchy(bp.Resources.Folders, folderKeys)...)

	// Validate tables and load schemas.
	if len(bp.Resources.Tables) > MaxTables {
		issues = append(issues, ValidationIssue{Code: "TABLE_LIMIT_EXCEEDED", Field: "resources.tables", Message: fmt.Sprintf("table count %d exceeds limit %d", len(bp.Resources.Tables), MaxTables)})
	}
	tableKeys := make(map[string]TableSpec, len(bp.Resources.Tables))
	tableColumns := make(map[string]map[string]ColumnDef, len(bp.Resources.Tables))
	for i, tbl := range bp.Resources.Tables {
		fieldPrefix := fmt.Sprintf("resources.tables[%d]", i)
		if !resourceKeyRe.MatchString(tbl.Key) {
			issues = append(issues, ValidationIssue{Code: "TABLE_KEY_INVALID", Field: fieldPrefix + ".key", Message: fmt.Sprintf("invalid table key %q", tbl.Key)})
		}
		if _, dup := tableKeys[tbl.Key]; dup {
			issues = append(issues, ValidationIssue{Code: "TABLE_KEY_DUPLICATE", Field: fieldPrefix + ".key", Message: fmt.Sprintf("duplicate table key %q", tbl.Key)})
		}
		tableKeys[tbl.Key] = tbl
		if tbl.FolderKey != nil && *tbl.FolderKey != "" {
			if _, ok := folderKeys[*tbl.FolderKey]; !ok {
				issues = append(issues, ValidationIssue{Code: "TABLE_FOLDER_MISSING", Field: fieldPrefix + ".folderKey", Message: fmt.Sprintf("folderKey %q not declared", *tbl.FolderKey)})
			}
		}
		issues = append(issues, validateNamePlaceholders(fieldPrefix+".name", tbl.Name, declaredParams)...)

		cols, err := LoadSchemaColumns(loaded.ContentDir, tbl.SchemaFile)
		if err != nil {
			issues = append(issues, ValidationIssue{Code: "SCHEMA_FILE_INVALID", File: tbl.SchemaFile, Field: fieldPrefix + ".schemaFile", Message: err.Error()})
			continue
		}
		if len(cols) == 0 || len(cols) > MaxColumnsPerTable {
			issues = append(issues, ValidationIssue{Code: "SCHEMA_COLUMN_COUNT", File: tbl.SchemaFile, Field: fieldPrefix + ".schemaFile", Message: fmt.Sprintf("column count %d must be between 1 and %d", len(cols), MaxColumnsPerTable)})
		}
		colMap := make(map[string]ColumnDef, len(cols))
		pkFound := false
		for _, col := range cols {
			if col.Key == "" {
				issues = append(issues, ValidationIssue{Code: "SCHEMA_COLUMN_KEY_EMPTY", File: tbl.SchemaFile, Message: "column key must not be empty"})
				continue
			}
			colMap[col.Key] = col
			if col.Key == tbl.PrimaryKey && col.PrimaryKey {
				pkFound = true
			}
			issues = append(issues, validateNamePlaceholders(col.Key+".title", col.Title, declaredParams)...)
			issues = append(issues, validateNamePlaceholders(col.Key+".description", col.Description, declaredParams)...)
		}
		if !pkFound {
			issues = append(issues, ValidationIssue{Code: "TABLE_PRIMARY_KEY_MISMATCH", File: tbl.SchemaFile, Field: fieldPrefix + ".primaryKey", Message: fmt.Sprintf("primaryKey %q must match a column with primaryKey: true", tbl.PrimaryKey)})
		}
		tableColumns[tbl.Key] = colMap
	}

	// Validate views.
	viewKeys := make(map[string]bool, len(bp.Resources.Views))
	for i, vw := range bp.Resources.Views {
		fieldPrefix := fmt.Sprintf("resources.views[%d]", i)
		if !resourceKeyRe.MatchString(vw.Key) {
			issues = append(issues, ValidationIssue{Code: "VIEW_KEY_INVALID", Field: fieldPrefix + ".key", Message: fmt.Sprintf("invalid view key %q", vw.Key)})
		}
		if viewKeys[vw.Key] {
			issues = append(issues, ValidationIssue{Code: "VIEW_KEY_DUPLICATE", Field: fieldPrefix + ".key", Message: fmt.Sprintf("duplicate view key %q", vw.Key)})
		}
		viewKeys[vw.Key] = true
		if _, ok := tableKeys[vw.TableKey]; !ok {
			issues = append(issues, ValidationIssue{Code: "VIEW_TABLE_MISSING", Field: fieldPrefix + ".tableKey", Message: fmt.Sprintf("tableKey %q not declared", vw.TableKey)})
		} else if vw.GroupColumnKey != "" {
			if cols, ok := tableColumns[vw.TableKey]; ok {
				if _, colOK := cols[vw.GroupColumnKey]; !colOK {
					issues = append(issues, ValidationIssue{Code: "VIEW_GROUP_COLUMN_MISSING", Field: fieldPrefix + ".groupColumnKey", Message: fmt.Sprintf("groupColumnKey %q not found in table %q", vw.GroupColumnKey, vw.TableKey)})
				}
			}
		}
		if vw.Type != "basic" && vw.Type != "pivot" {
			issues = append(issues, ValidationIssue{Code: "VIEW_TYPE_INVALID", Field: fieldPrefix + ".type", Message: fmt.Sprintf("view type must be \"basic\" or \"pivot\", got %q", vw.Type)})
		}
		issues = append(issues, validateNamePlaceholders(fieldPrefix+".name", vw.Name, declaredParams)...)
	}

	// Validate pages.
	pageKeys := make(map[string]bool, len(bp.Resources.Pages))
	for i, pg := range bp.Resources.Pages {
		fieldPrefix := fmt.Sprintf("resources.pages[%d]", i)
		if !resourceKeyRe.MatchString(pg.Key) {
			issues = append(issues, ValidationIssue{Code: "PAGE_KEY_INVALID", Field: fieldPrefix + ".key", Message: fmt.Sprintf("invalid page key %q", pg.Key)})
		}
		if pageKeys[pg.Key] {
			issues = append(issues, ValidationIssue{Code: "PAGE_KEY_DUPLICATE", Field: fieldPrefix + ".key", Message: fmt.Sprintf("duplicate page key %q", pg.Key)})
		}
		pageKeys[pg.Key] = true
		if pg.FolderKey != nil && *pg.FolderKey != "" {
			if _, ok := folderKeys[*pg.FolderKey]; !ok {
				issues = append(issues, ValidationIssue{Code: "PAGE_FOLDER_MISSING", Field: fieldPrefix + ".folderKey", Message: fmt.Sprintf("folderKey %q not declared", *pg.FolderKey)})
			}
		}
		for _, dep := range pg.DependsOnTables {
			if _, ok := tableKeys[dep]; !ok {
				issues = append(issues, ValidationIssue{Code: "PAGE_TABLE_DEP_MISSING", Field: fieldPrefix + ".dependsOnTables", Message: fmt.Sprintf("table %q not declared", dep)})
			}
		}
		if pg.BindingTarget != "" && pg.BindingTarget != DefaultBindingName {
			issues = append(issues, ValidationIssue{Code: "PAGE_BINDING_TARGET_INVALID", Field: fieldPrefix + ".bindingTarget", Message: fmt.Sprintf("bindingTarget must be %q, got %q", DefaultBindingName, pg.BindingTarget)})
		}
		if pg.LegacyBindingAlias != "" && !bindingAliasRe.MatchString(pg.LegacyBindingAlias) {
			issues = append(issues, ValidationIssue{Code: "PAGE_LEGACY_ALIAS_INVALID", Field: fieldPrefix + ".legacyBindingAlias", Message: fmt.Sprintf("invalid legacyBindingAlias %q", pg.LegacyBindingAlias)})
		}
		issues = append(issues, validateNamePlaceholders(fieldPrefix+".name", pg.Name, declaredParams)...)

		fullPath, err := ResolveSafeFile(loaded.ContentDir, pg.HTMLTemplate)
		if err != nil {
			issues = append(issues, ValidationIssue{Code: "PAGE_TEMPLATE_PATH_INVALID", File: pg.HTMLTemplate, Field: fieldPrefix + ".htmlTemplate", Message: err.Error()})
			continue
		}
		htmlBytes, err := os.ReadFile(fullPath)
		if err != nil {
			issues = append(issues, ValidationIssue{Code: "PAGE_TEMPLATE_READ_FAILED", File: pg.HTMLTemplate, Field: fieldPrefix + ".htmlTemplate", Message: err.Error()})
			continue
		}
		issues = append(issues, ValidateTemplateHTML(pg.HTMLTemplate, string(htmlBytes), declaredParams, bp.AIAdaptation.PageInvariants)...)
	}

	// Validate demoData limits, sample:: primary key prefix, and secret scan.
	totalDemoRows := 0
	if bp.DemoData != nil {
		maxPerTable := MaxDemoRowsTable
		maxTotal := MaxDemoRowsTotal
		maxFileBytes := MaxDemoFileBytes
		if bp.DemoData.Limits != nil {
			if bp.DemoData.Limits.MaxRowsPerTable > 0 && bp.DemoData.Limits.MaxRowsPerTable < maxPerTable {
				maxPerTable = bp.DemoData.Limits.MaxRowsPerTable
			}
			if bp.DemoData.Limits.MaxTotalRows > 0 && bp.DemoData.Limits.MaxTotalRows < maxTotal {
				maxTotal = bp.DemoData.Limits.MaxTotalRows
			}
			if bp.DemoData.Limits.MaxFileBytes > 0 && bp.DemoData.Limits.MaxFileBytes < maxFileBytes {
				maxFileBytes = bp.DemoData.Limits.MaxFileBytes
			}
		}
		pkPrefix := DemoPKPrefix(bp)
		for i, ds := range bp.DemoData.Datasets {
			tbl, ok := tableKeys[ds.TableKey]
			if !ok {
				issues = append(issues, ValidationIssue{Code: "DEMO_TABLE_MISSING", Field: fmt.Sprintf("demoData.datasets[%d].tableKey", i), Message: fmt.Sprintf("tableKey %q not declared", ds.TableKey)})
				continue
			}
			fullPath, err := ResolveSafeFile(loaded.ContentDir, ds.File)
			if err != nil {
				issues = append(issues, ValidationIssue{Code: "DEMO_FILE_PATH_INVALID", File: ds.File, Message: err.Error()})
				continue
			}
			raw, err := os.ReadFile(fullPath)
			if err != nil {
				issues = append(issues, ValidationIssue{Code: "DEMO_FILE_READ_FAILED", File: ds.File, Message: err.Error()})
				continue
			}
			if len(raw) > maxFileBytes {
				issues = append(issues, ValidationIssue{Code: "DEMO_FILE_TOO_LARGE", File: ds.File, Message: fmt.Sprintf("size %d bytes exceeds limit %d bytes", len(raw), maxFileBytes)})
			}
			issues = append(issues, ScanTextForSecretsAndInternalURLs(ds.File, string(raw))...)
			var rows []map[string]interface{}
			if err := json.Unmarshal(raw, &rows); err != nil {
				issues = append(issues, ValidationIssue{Code: "DEMO_JSON_INVALID", File: ds.File, Message: err.Error()})
				continue
			}
			if len(rows) > maxPerTable {
				issues = append(issues, ValidationIssue{Code: "DEMO_ROWS_PER_TABLE_EXCEEDED", File: ds.File, Message: fmt.Sprintf("row count %d exceeds per-table limit %d", len(rows), maxPerTable)})
			}
			totalDemoRows += len(rows)
			for rIdx, row := range rows {
				pkVal, ok := row[tbl.PrimaryKey].(string)
				if !ok || !strings.HasPrefix(pkVal, pkPrefix) {
					issues = append(issues, ValidationIssue{
						Code:    "DEMO_PK_PREFIX_REQUIRED",
						File:    ds.File,
						Field:   fmt.Sprintf("[%d].%s", rIdx, tbl.PrimaryKey),
						Message: fmt.Sprintf("demo row primary key must start with %q", pkPrefix),
					})
				}
			}
		}
		if totalDemoRows > maxTotal {
			issues = append(issues, ValidationIssue{Code: "DEMO_TOTAL_ROWS_EXCEEDED", Field: "demoData", Message: fmt.Sprintf("total demo rows %d exceeds limit %d", totalDemoRows, maxTotal)})
		}
	}

	// Validate optional ingestionContracts file paths.
	if bp.IngestionContracts != nil {
		if bp.IngestionContracts.DocFile != "" {
			if fullPath, err := ResolveSafeFile(loaded.ContentDir, bp.IngestionContracts.DocFile); err != nil {
				issues = append(issues, ValidationIssue{Code: "INGESTION_PATH_INVALID", File: bp.IngestionContracts.DocFile, Message: err.Error()})
			} else if _, err := os.Stat(fullPath); err != nil {
				issues = append(issues, ValidationIssue{Code: "INGESTION_FILE_MISSING", File: bp.IngestionContracts.DocFile, Message: err.Error()})
			}
		}
		for _, csv := range bp.IngestionContracts.CSVTemplates {
			if _, ok := tableKeys[csv.TableKey]; !ok {
				issues = append(issues, ValidationIssue{Code: "INGESTION_TABLE_MISSING", File: csv.File, Message: fmt.Sprintf("tableKey %q not declared", csv.TableKey)})
			}
			if fullPath, err := ResolveSafeFile(loaded.ContentDir, csv.File); err != nil {
				issues = append(issues, ValidationIssue{Code: "INGESTION_PATH_INVALID", File: csv.File, Message: err.Error()})
			} else if _, err := os.Stat(fullPath); err != nil {
				issues = append(issues, ValidationIssue{Code: "INGESTION_FILE_MISSING", File: csv.File, Message: err.Error()})
			}
		}
	}

	// Validate aiAdaptation protection contract.
	if bp.AIAdaptation.PolicyVersion != "1" {
		issues = append(issues, ValidationIssue{Code: "AI_POLICY_VERSION_INVALID", Field: "aiAdaptation.policyVersion", Message: fmt.Sprintf("expected \"1\", got %q", bp.AIAdaptation.PolicyVersion)})
	}
	forbidSet := make(map[string]bool, len(bp.AIAdaptation.Forbid))
	for _, f := range bp.AIAdaptation.Forbid {
		forbidSet[f] = true
	}
	for _, req := range BaselineForbidRules {
		if !forbidSet[req] {
			issues = append(issues, ValidationIssue{
				Code:    "AI_FORBID_RULE_MISSING",
				Field:   "aiAdaptation.forbid",
				Message: fmt.Sprintf("mandatory forbid rule %q is missing", req),
			})
		}
	}
	if bp.AIAdaptation.PageInvariants != nil {
		inv := bp.AIAdaptation.PageInvariants
		if inv.PublishMode != "" && inv.PublishMode != "draft_only" {
			issues = append(issues, ValidationIssue{Code: "AI_PUBLISH_MODE_FORBIDDEN", Field: "aiAdaptation.pageInvariants.publishMode", Message: "publishMode must be \"draft_only\""})
		}
		if inv.RequireBindingsAnchor != "" && inv.RequireBindingsAnchor != BindingsAnchor {
			issues = append(issues, ValidationIssue{Code: "AI_ANCHOR_INVALID", Field: "aiAdaptation.pageInvariants.requireBindingsAnchor", Message: fmt.Sprintf("expected %q, got %q", BindingsAnchor, inv.RequireBindingsAnchor)})
		}
	}
	for tblKey, pt := range bp.AIAdaptation.ProtectedTables {
		cols, ok := tableColumns[tblKey]
		if !ok {
			issues = append(issues, ValidationIssue{Code: "AI_PROTECTED_TABLE_MISSING", Field: "aiAdaptation.protectedTables." + tblKey, Message: fmt.Sprintf("table %q not declared", tblKey)})
			continue
		}
		if pt.PrimaryKey != "" {
			if _, ok := cols[pt.PrimaryKey]; !ok {
				issues = append(issues, ValidationIssue{Code: "AI_PROTECTED_PK_MISSING", Field: "aiAdaptation.protectedTables." + tblKey + ".primaryKey", Message: fmt.Sprintf("primary key column %q not found", pt.PrimaryKey)})
			}
		}
		for _, rc := range pt.RequiredColumns {
			if _, ok := cols[rc]; !ok {
				issues = append(issues, ValidationIssue{Code: "AI_REQUIRED_COL_MISSING", Field: "aiAdaptation.protectedTables." + tblKey + ".requiredColumns", Message: fmt.Sprintf("required column %q not found", rc)})
			}
		}
		for _, pc := range pt.PreserveColumns {
			if _, ok := cols[pc]; !ok {
				issues = append(issues, ValidationIssue{Code: "AI_PRESERVE_COL_MISSING", Field: "aiAdaptation.protectedTables." + tblKey + ".preserveColumns", Message: fmt.Sprintf("preserve column %q not found", pc)})
			}
		}
	}

	return &ValidationReport{
		OK:              len(issues) == 0,
		BlueprintPath:   loaded.Path,
		BlueprintSHA256: loaded.SHA256,
		TemplateKey:     bp.TemplateKey,
		TemplateVersion: bp.TemplateVersion,
		FolderCount:     len(bp.Resources.Folders),
		TableCount:      len(bp.Resources.Tables),
		ViewCount:       len(bp.Resources.Views),
		PageCount:       len(bp.Resources.Pages),
		DemoRowTotal:    totalDemoRows,
		ResolvedParams:  resolved.Typed,
		Issues:          issues,
	}, resolved
}

func validateNamePlaceholders(field, value string, declared map[string]ParameterDef) []ValidationIssue {
	var issues []ValidationIssue
	for _, m := range placeholderBlockRe.FindAllStringSubmatch(value, -1) {
		pm := validParamTokenRe.FindStringSubmatch(m[1])
		if pm == nil || pm[1] != "param" {
			issues = append(issues, ValidationIssue{Code: "PLACEHOLDER_INVALID", Field: field, Message: fmt.Sprintf("only {{param.<key>}} is allowed in %s", field)})
			continue
		}
		def, ok := declared[pm[2]]
		if !ok {
			issues = append(issues, ValidationIssue{Code: "PLACEHOLDER_UNDECLARED", Field: field, Message: fmt.Sprintf("undeclared parameter %q", pm[2])})
		} else if def.Sensitive {
			issues = append(issues, ValidationIssue{Code: "PLACEHOLDER_SENSITIVE", Field: field, Message: fmt.Sprintf("sensitive parameter %q not allowed in %s", pm[2], field)})
		}
	}
	return issues
}

func validateFolderHierarchy(folders []FolderSpec, folderKeys map[string]FolderSpec) []ValidationIssue {
	var issues []ValidationIssue
	for _, fld := range folders {
		depth := 1
		seen := map[string]bool{fld.Key: true}
		cur := fld.ParentKey
		for cur != nil && *cur != "" {
			if seen[*cur] {
				issues = append(issues, ValidationIssue{Code: "FOLDER_CYCLE", Field: "resources.folders." + fld.Key, Message: fmt.Sprintf("cycle detected involving folder %q", *cur)})
				break
			}
			parent, ok := folderKeys[*cur]
			if !ok {
				issues = append(issues, ValidationIssue{Code: "FOLDER_PARENT_MISSING", Field: "resources.folders." + fld.Key, Message: fmt.Sprintf("parentKey %q not declared", *cur)})
				break
			}
			seen[*cur] = true
			depth++
			if depth > MaxFolderDepth {
				issues = append(issues, ValidationIssue{Code: "FOLDER_DEPTH_EXCEEDED", Field: "resources.folders." + fld.Key, Message: fmt.Sprintf("folder nesting exceeds max depth %d", MaxFolderDepth)})
				break
			}
			cur = parent.ParentKey
		}
	}
	return issues
}

// LoadSchemaColumns parses a table schema JSON array from contentDir/relPath.
func LoadSchemaColumns(contentDir, relPath string) ([]ColumnDef, error) {
	fullPath, err := ResolveSafeFile(contentDir, relPath)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, err
	}
	var rawList []map[string]interface{}
	if err := json.Unmarshal(raw, &rawList); err != nil {
		return nil, fmt.Errorf("schema must be a JSON array: %w", err)
	}
	var cols []ColumnDef
	if err := json.Unmarshal(raw, &cols); err != nil {
		return nil, err
	}
	for i := range cols {
		cols[i].Extra = rawList[i]
	}
	return cols, nil
}

// AdaptationDiffRequest describes a proposed AI post-install change for policy verification.
type AdaptationDiffRequest struct {
	DeleteTables        []string            `json:"deleteTables,omitempty"`
	TableColumnChanges  []TableColumnChange `json:"tableColumnChanges,omitempty"`
	OverwriteDataFields map[string][]string `json:"overwriteDataFields,omitempty"`
	PublishPages        []string            `json:"publishPages,omitempty"`
	PageHTMLUpdates     map[string]string   `json:"pageHtmlUpdates,omitempty"`
}

// TableColumnChange describes proposed schema mutations on a managed table.
type TableColumnChange struct {
	TableKey        string      `json:"tableKey"`
	ProposedColumns []ColumnDef `json:"proposedColumns"`
}

// ValidateAdaptationDiff enforces all 8 aiAdaptation.forbid rules and protectedTables invariants.
func ValidateAdaptationDiff(bp *Blueprint, existingSchemas map[string][]ColumnDef, req AdaptationDiffRequest) []ValidationIssue {
	issues := make([]ValidationIssue, 0)
	forbid := make(map[string]bool, len(bp.AIAdaptation.Forbid))
	for _, r := range bp.AIAdaptation.Forbid {
		forbid[r] = true
	}

	if forbid["table_delete"] && len(req.DeleteTables) > 0 {
		issues = append(issues, ValidationIssue{
			Code:    "FORBID_TABLE_DELETE",
			Message: fmt.Sprintf("deleting tables is forbidden: %s", strings.Join(req.DeleteTables, ", ")),
		})
	}
	if forbid["auto_publish_page"] && len(req.PublishPages) > 0 {
		issues = append(issues, ValidationIssue{
			Code:    "FORBID_AUTO_PUBLISH_PAGE",
			Message: fmt.Sprintf("auto-publishing pages is forbidden: %s", strings.Join(req.PublishPages, ", ")),
		})
	}

	for tblKey, fields := range req.OverwriteDataFields {
		if !forbid["overwrite_preserve_columns"] {
			continue
		}
		preserve := preserveColumnSet(bp, tblKey)
		for _, f := range fields {
			if preserve[f] {
				issues = append(issues, ValidationIssue{
					Code:    "FORBID_OVERWRITE_PRESERVE_COLUMNS",
					Field:   tblKey + "." + f,
					Message: fmt.Sprintf("overwriting preserve column %q on table %q is forbidden", f, tblKey),
				})
			}
		}
	}

	for _, change := range req.TableColumnChanges {
		existing := existingSchemas[change.TableKey]
		proposedByKey := make(map[string]ColumnDef, len(change.ProposedColumns))
		for _, col := range change.ProposedColumns {
			proposedByKey[col.Key] = col
		}
		pt := bp.AIAdaptation.ProtectedTables[change.TableKey]
		for _, oldCol := range existing {
			newCol, exists := proposedByKey[oldCol.Key]
			if !exists {
				if forbid["column_delete"] {
					issues = append(issues, ValidationIssue{
						Code:    "FORBID_COLUMN_DELETE",
						Field:   change.TableKey + "." + oldCol.Key,
						Message: fmt.Sprintf("deleting column %q from table %q is forbidden", oldCol.Key, change.TableKey),
					})
				}
				continue
			}
			if forbid["column_change_type"] && oldCol.Type != "" && newCol.Type != "" && oldCol.Type != newCol.Type {
				issues = append(issues, ValidationIssue{
					Code:    "FORBID_COLUMN_CHANGE_TYPE",
					Field:   change.TableKey + "." + oldCol.Key,
					Message: fmt.Sprintf("changing type of column %q from %q to %q is forbidden", oldCol.Key, oldCol.Type, newCol.Type),
				})
			}
			if forbid["primary_key_modify"] && oldCol.PrimaryKey != newCol.PrimaryKey {
				issues = append(issues, ValidationIssue{
					Code:    "FORBID_PRIMARY_KEY_MODIFY",
					Field:   change.TableKey + "." + oldCol.Key,
					Message: fmt.Sprintf("modifying primaryKey flag of column %q is forbidden", oldCol.Key),
				})
			}
		}
		if forbid["primary_key_modify"] && pt.PrimaryKey != "" {
			if pkCol, ok := proposedByKey[pt.PrimaryKey]; !ok || !pkCol.PrimaryKey {
				issues = append(issues, ValidationIssue{
					Code:    "FORBID_PRIMARY_KEY_MODIFY",
					Field:   change.TableKey + "." + pt.PrimaryKey,
					Message: fmt.Sprintf("protected primary key %q must remain primaryKey: true", pt.PrimaryKey),
				})
			}
		}
	}

	for pageKey, html := range req.PageHTMLUpdates {
		pageIssues := scanPageSecurity("page:"+pageKey, html, bp.AIAdaptation.PageInvariants)
		for _, iss := range pageIssues {
			if strings.HasPrefix(iss.Code, "SECRET_") && forbid["inject_credentials"] {
				issues = append(issues, ValidationIssue{Code: "FORBID_INJECT_CREDENTIALS", File: iss.File, Message: iss.Message})
			} else if (strings.HasPrefix(iss.Code, "EXTERNAL_") || iss.Code == "GATEWAY_DIRECT_CALL_FORBIDDEN") && forbid["external_network_fetch"] {
				issues = append(issues, ValidationIssue{Code: "FORBID_EXTERNAL_NETWORK_FETCH", File: iss.File, Message: iss.Message})
			} else {
				issues = append(issues, iss)
			}
		}
	}

	return issues
}

func preserveColumnSet(bp *Blueprint, tableKey string) map[string]bool {
	out := make(map[string]bool)
	for _, t := range bp.Resources.Tables {
		if t.Key == tableKey {
			for _, c := range t.PreserveColumns {
				out[c] = true
			}
		}
	}
	if pt, ok := bp.AIAdaptation.ProtectedTables[tableKey]; ok {
		for _, c := range pt.PreserveColumns {
			out[c] = true
		}
	}
	return out
}
