// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/lingtong/cli/internal/cmdutil"
	"github.com/lingtong/cli/internal/config"
	"github.com/lingtong/cli/internal/output"
	"github.com/lingtong/cli/internal/skills"
)

func TestNewCmdTemplate_Subcommands(t *testing.T) {
	f := &cmdutil.Factory{
		Config:    &config.Config{},
		IOStreams: &output.IOStreams{Out: &bytes.Buffer{}, ErrOut: &bytes.Buffer{}},
	}
	cmd := NewCmdTemplate(f)
	want := map[string]bool{
		"validate":   false,
		"plan":       false,
		"install":    false,
		"status":     false,
		"uninstall":  false,
		"purge-demo": false,
	}
	for _, c := range cmd.Commands() {
		want[c.Name()] = true
	}
	for name, ok := range want {
		if !ok {
			t.Errorf("missing subcommand %q", name)
		}
	}
}

func TestTemplateValidateCommand_Envelope(t *testing.T) {
	dir := t.TempDir()
	writeMinimal := func(rel, content string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	writeMinimal("content/blueprint.json", `{
		"schema": "lingtong-app-blueprint/1",
		"templateKey": "demo-board",
		"templateVersion": "0.1.0",
		"target": {"appType": "kmMDTable", "pagePublishPolicy": "draft_only"},
		"parameters": [{"key": "title", "label": "Title", "type": "string", "required": true, "defaultValue": "Demo"}],
		"resources": {
			"folders": [],
			"tables": [{"key": "items", "name": "Items", "schemaFile": "schemas/items.json", "sort": 0, "primaryKey": "recordKey"}],
			"views": [],
			"pages": [{"key": "home", "name": "Home", "htmlTemplate": "pages/home.html.tmpl", "sort": 0}]
		},
		"aiAdaptation": {
			"policyVersion": "1",
			"forbid": ["table_delete","column_delete","column_change_type","primary_key_modify","overwrite_preserve_columns","auto_publish_page","inject_credentials","external_network_fetch"]
		}
	}`)
	writeMinimal("content/schemas/items.json", `[{"key":"recordKey","title":"Key","type":"text","primaryKey":true}]`)
	writeMinimal("content/pages/home.html.tmpl", `<html><body><h1>{{param.title}}</h1><!-- LINGTONG_APP_BINDINGS_INJECT --></body></html>`)

	var out bytes.Buffer
	f := &cmdutil.Factory{
		Config:    &config.Config{},
		IOStreams: &output.IOStreams{Out: &out, ErrOut: &bytes.Buffer{}},
		Envelope:  true,
	}
	cmd := NewCmdTemplate(f)
	cmd.SetArgs([]string{"validate", "--dir", dir})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("validate command failed: %v\nout=%s", err, out.String())
	}
	var env output.Envelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("invalid envelope JSON: %v\n%s", err, out.String())
	}
	if !env.OK || env.Identity != "template.validate" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}

func TestEmbeddedSkillContainsTemplateInstall(t *testing.T) {
	// Verify file exists in real source tree (root embedded FS test runs in root package).
	path := filepath.Join("..", "..", "skills", "lingtong-template-install", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing skill file %s: %v", path, err)
	}
	if !bytes.Contains(data, []byte("name: lingtong-template-install")) || !bytes.Contains(data, []byte("preserveColumns")) {
		t.Fatalf("skill file missing required metadata or guardrails")
	}
	_ = skills.FS()
	_ = fs.ErrNotExist
}
