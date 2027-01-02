// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// PageBindings matches Spec v1.1 window.__LT_APP_BINDINGS__ schema (lingtong-page-bindings/1).
type PageBindings struct {
	Schema          string                   `json:"schema"`
	InstallationKey string                   `json:"installationKey"`
	TemplateKey     string                   `json:"templateKey"`
	TemplateVersion string                   `json:"templateVersion"`
	APIBase         string                   `json:"apiBase"`
	Params          map[string]interface{}   `json:"params"`
	Tables          map[string]TableBindings `json:"tables"`
}

// TableBindings maps a logical table key to tenant-specific IDs and column maps.
type TableBindings struct {
	BasicDataID int               `json:"basicDataId"`
	SchemaID    int               `json:"schemaId"`
	Version     int               `json:"version"`
	IDToKey     map[string]string `json:"idToKey"`
	KeyToID     map[string]string `json:"keyToId"`
}

// RenderName replaces controlled {{param.<key>}} placeholders in folder/table/view/page names.
func RenderName(tmpl string, rawParams map[string]string) (string, error) {
	var renderErr error
	out := placeholderBlockRe.ReplaceAllStringFunc(tmpl, func(match string) string {
		if renderErr != nil {
			return match
		}
		inner := match[2 : len(match)-2]
		pm := validParamTokenRe.FindStringSubmatch(inner)
		if pm == nil || pm[1] != "param" {
			renderErr = fmt.Errorf("unsupported name placeholder %s", match)
			return match
		}
		val, ok := rawParams[pm[2]]
		if !ok {
			renderErr = fmt.Errorf("missing parameter %q for name template %q", pm[2], tmpl)
			return match
		}
		return val
	})
	if renderErr != nil {
		return "", renderErr
	}
	return out, nil
}

// RenderPageHTML renders {{param.*}} (HTML-escaped) and {{param_json.*}} (script-safe JSON),
// injects window.__LT_APP_BINDINGS__ (plus optional legacyBindingAlias), and runs ValidateRenderedHTML.
func RenderPageHTML(
	file string,
	tmpl string,
	rawParams map[string]string,
	typedParams map[string]interface{},
	bindings PageBindings,
	legacyAlias string,
	invariants *PageInvariantsSpec,
) (string, error) {
	anchor := BindingsAnchor
	if invariants != nil && strings.TrimSpace(invariants.RequireBindingsAnchor) != "" {
		anchor = invariants.RequireBindingsAnchor
	}
	if strings.Count(tmpl, anchor) != 1 {
		return "", fmt.Errorf("page template %s must contain exactly one %s anchor", file, anchor)
	}

	var renderErr error
	rendered := placeholderBlockRe.ReplaceAllStringFunc(tmpl, func(match string) string {
		if renderErr != nil {
			return match
		}
		inner := match[2 : len(match)-2]
		pm := validParamTokenRe.FindStringSubmatch(inner)
		if pm == nil {
			renderErr = fmt.Errorf("page template %s has invalid placeholder %s", file, match)
			return match
		}
		mode, key := pm[1], pm[2]
		if mode == "param" {
			val, ok := rawParams[key]
			if !ok {
				renderErr = fmt.Errorf("page template %s references missing parameter %q", file, key)
				return match
			}
			return html.EscapeString(val)
		}
		val, ok := typedParams[key]
		if !ok {
			renderErr = fmt.Errorf("page template %s references missing parameter %q", file, key)
			return match
		}
		safeJSON, err := marshalScriptSafeJSON(val)
		if err != nil {
			renderErr = err
			return match
		}
		return safeJSON
	})
	if renderErr != nil {
		return "", renderErr
	}

	bindingsJSON, err := marshalScriptSafeJSON(bindings)
	if err != nil {
		return "", fmt.Errorf("marshal page bindings: %w", err)
	}
	var sb strings.Builder
	sb.WriteString("<script>\n")
	sb.WriteString(DefaultBindingName)
	sb.WriteString(" = ")
	sb.WriteString(bindingsJSON)
	sb.WriteString(";\n")
	if legacyAlias != "" {
		if !bindingAliasRe.MatchString(legacyAlias) {
			return "", fmt.Errorf("invalid legacyBindingAlias %q", legacyAlias)
		}
		sb.WriteString(legacyAlias)
		sb.WriteString(" = ")
		sb.WriteString(DefaultBindingName)
		sb.WriteString(";\n")
	}
	sb.WriteString("</script>")

	finalHTML := strings.Replace(rendered, anchor, sb.String(), 1)
	if issues := ValidateRenderedHTML(file, finalHTML, invariants); len(issues) > 0 {
		msgs := make([]string, 0, len(issues))
		for _, iss := range issues {
			msgs = append(msgs, iss.Error())
		}
		return "", fmt.Errorf("rendered page %s failed security validation: %s", file, strings.Join(msgs, "; "))
	}
	return finalHTML, nil
}

// marshalScriptSafeJSON encodes v as JSON and escapes characters that could break out of <script>.
func marshalScriptSafeJSON(v interface{}) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	s := string(b)
	s = strings.ReplaceAll(s, "<", `\u003c`)
	s = strings.ReplaceAll(s, ">", `\u003e`)
	s = strings.ReplaceAll(s, "&", `\u0026`)
	s = strings.ReplaceAll(s, "\u2028", `\u2028`)
	s = strings.ReplaceAll(s, "\u2029", `\u2029`)
	return s, nil
}
