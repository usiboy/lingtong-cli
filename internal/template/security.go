// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ValidationIssue describes one actionable finding from offline validation or security scan.
type ValidationIssue struct {
	Code    string `json:"code"`
	Field   string `json:"field,omitempty"`
	File    string `json:"file,omitempty"`
	Message string `json:"message"`
}

func (v ValidationIssue) Error() string {
	loc := v.File
	if v.Field != "" {
		if loc != "" {
			loc += " (" + v.Field + ")"
		} else {
			loc = v.Field
		}
	}
	if loc != "" {
		return fmt.Sprintf("[%s] %s: %s", v.Code, loc, v.Message)
	}
	return fmt.Sprintf("[%s] %s", v.Code, v.Message)
}

var (
	placeholderBlockRe = regexp.MustCompile(`\{\{([^}]*)\}\}`)
	validParamTokenRe  = regexp.MustCompile(`^\s*(param|param_json)\.([a-zA-Z][a-zA-Z0-9_-]*)\s*$`)
	serverTemplateRe   = regexp.MustCompile(`<%|%>|\{%|%\}`)

	secretPatterns = []struct {
		code string
		desc string
		re   *regexp.Regexp
	}{
		{"SECRET_PREFIX_APK", "hardcoded apk- credential prefix", regexp.MustCompile(`\bapk-[A-Za-z0-9_-]{8,}`)},
		{"SECRET_PREFIX_LTM", "hardcoded ltm-/ltm_ credential prefix", regexp.MustCompile(`\bltm[-_][A-Za-z0-9_-]{8,}`)},
		{"SECRET_PREFIX_LTI", "hardcoded lti-/lti_ credential prefix", regexp.MustCompile(`\blti[-_][A-Za-z0-9_-]{8,}`)},
		{"SECRET_PREFIX_GLPAT", "hardcoded GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{12,}`)},
		{"SECRET_PREFIX_GHP", "hardcoded GitHub token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{16,}`)},
		{"SECRET_PREFIX_SK", "hardcoded sk- API key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)},
		{"SECRET_PRIVATE_KEY", "embedded private key block", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
		{"SECRET_BEARER", "hardcoded Bearer token", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._-]{16,}`)},
		{"SECRET_ASSIGNMENT", "hardcoded credential assignment", regexp.MustCompile(`(?i)(?:api[_-]?key|access[_-]?key|access[_-]?token|auth[_-]?token|secret[_-]?key|password|passwd|client[_-]?secret|private[_-]?token)\s*[:=]\s*["']([^"'\s]{6,})["']`)},
	}

	internalHostPatterns = []struct {
		desc string
		re   *regexp.Regexp
	}{
		{"internal GitLab host git2.superboss.cc", regexp.MustCompile(`(?i)git2\.superboss\.cc`)},
		{"private IPv4 192.168.x.x", regexp.MustCompile(`\b192\.168\.\d{1,3}\.\d{1,3}\b`)},
		{"private IPv4 10.x.x.x", regexp.MustCompile(`\b10\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)},
		{"private IPv4 172.16-31.x.x", regexp.MustCompile(`\b172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}\b`)},
		{"loopback host 127.0.0.1", regexp.MustCompile(`\b127\.0\.0\.1\b`)},
		{"localhost URL", regexp.MustCompile(`(?i)https?://localhost(?::\d+)?\b`)},
	}

	scriptSrcRe       = regexp.MustCompile(`(?is)<script[^>]*\bsrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	externalFetchRe   = regexp.MustCompile(`(?is)\bfetch\s*\(\s*["'\x60]((?:https?:)?//[^"'\x60]+)`)
	externalXHRRe     = regexp.MustCompile(`(?is)\.open\s*\([^,]+,\s*["'\x60]((?:https?:)?//[^"'\x60]+)`)
	externalWSRe      = regexp.MustCompile(`(?is)\bnew\s+WebSocket\s*\(\s*["'\x60]((?:wss?:)?//[^"'\x60]+)`)
	externalBeaconRe  = regexp.MustCompile(`(?is)\bsendBeacon\s*\(\s*["'\x60]((?:https?:)?//[^"'\x60]+)`)
	externalSSEventRe = regexp.MustCompile(`(?is)\bnew\s+EventSource\s*\(\s*["'\x60]((?:https?:)?//[^"'\x60]+)`)
	formActionRe      = regexp.MustCompile(`(?is)<form[^>]*\baction\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	gwDirectCallRe    = regexp.MustCompile(`(?i)(?:fetch|open|sendBeacon|EventSource)\s*\([^)]*["'\x60]/gw/`)
	gwLiteralRe       = regexp.MustCompile(`["'\x60]/gw/[a-zA-Z0-9_/-]+`)
	docCookieRe       = regexp.MustCompile(`\bdocument\.cookie\b`)
	storageSecretRe   = regexp.MustCompile(`(?i)\b(?:localStorage|sessionStorage)\b[^\n;]{0,80}(?:token|auth|cookie|secret|jwt|session|api[_-]?key)`)
	dangerousProtoRe  = regexp.MustCompile(`(?i)(?:javascript:|vbscript:|data\s*:\s*text/html)`)
	execHookRe        = regexp.MustCompile(`\b(?:eval\s*\(|new\s+Function\s*\()`)
	fetchCallRe       = regexp.MustCompile(`\bfetch\s*\(`)
	credentialsInclRe = regexp.MustCompile(`(?is)\bcredentials\s*:\s*["']include["']`)
)

// isAllowlistedScriptSrc allows same-origin relative scripts and official kuaimai-page-sdk on ltpass/superboss HTTPS hosts.
func isAllowlistedScriptSrc(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return true
	}
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return true
	}
	if !strings.HasPrefix(strings.ToLower(s), "https://") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	isAllowedHost := strings.HasSuffix(host, ".ltpass.com") || host == "ltpass.com" ||
		strings.HasSuffix(host, ".superboss.cc") || host == "superboss.cc"
	if !isAllowedHost {
		return false
	}
	return strings.Contains(strings.ToLower(u.Path), "kuaimai-page-sdk") ||
		strings.HasSuffix(strings.ToLower(u.Path), "/page-sdk.js")
}

// ScanTextForSecretsAndInternalURLs checks text (e.g. demo-data JSON or state JSON) for credentials or internal hosts.
func ScanTextForSecretsAndInternalURLs(file, text string) []ValidationIssue {
	var issues []ValidationIssue
	for _, p := range secretPatterns {
		if p.re.MatchString(text) {
			issues = append(issues, ValidationIssue{
				Code:    p.code,
				File:    file,
				Message: fmt.Sprintf("detected %s", p.desc),
			})
		}
	}
	for _, h := range internalHostPatterns {
		if h.re.MatchString(text) {
			issues = append(issues, ValidationIssue{
				Code:    "INTERNAL_HOST_FORBIDDEN",
				File:    file,
				Message: fmt.Sprintf("detected %s", h.desc),
			})
		}
	}
	return issues
}

// ScanSecretLiteralsOnly checks text for credential literals (safe for state files storing the user's configured host).
func ScanSecretLiteralsOnly(file, text string) []ValidationIssue {
	var issues []ValidationIssue
	for _, p := range secretPatterns {
		if p.re.MatchString(text) {
			issues = append(issues, ValidationIssue{
				Code:    p.code,
				File:    file,
				Message: fmt.Sprintf("detected %s", p.desc),
			})
		}
	}
	return issues
}

// ValidateTemplateHTML runs static security and placeholder validation on an unrendered .html.tmpl file.
func ValidateTemplateHTML(file, html string, declaredParams map[string]ParameterDef, invariants *PageInvariantsSpec) []ValidationIssue {
	issues := make([]ValidationIssue, 0)
	if len(html) == 0 {
		return append(issues, ValidationIssue{Code: "PAGE_EMPTY", File: file, Message: "page template is empty"})
	}
	if len([]byte(html)) > MaxPageBytes {
		issues = append(issues, ValidationIssue{
			Code:    "PAGE_TOO_LARGE",
			File:    file,
			Message: fmt.Sprintf("page template size %d bytes exceeds limit %d bytes", len([]byte(html)), MaxPageBytes),
		})
	}

	anchor := BindingsAnchor
	if invariants != nil && strings.TrimSpace(invariants.RequireBindingsAnchor) != "" {
		anchor = invariants.RequireBindingsAnchor
	}
	count := strings.Count(html, anchor)
	if count != 1 {
		issues = append(issues, ValidationIssue{
			Code:    "PAGE_BINDINGS_ANCHOR",
			File:    file,
			Message: fmt.Sprintf("must contain exactly 1 bindings anchor %q, found %d", anchor, count),
		})
	}

	if serverTemplateRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "SERVER_TEMPLATE_FORBIDDEN",
			File:    file,
			Message: "server-side template syntax (<%, %>, {%, %}) is forbidden",
		})
	}

	// Validate controlled placeholders {{param.<key>}} and {{param_json.<key>}}.
	// JS template literals ${...} are intentionally NOT restricted.
	matches := placeholderBlockRe.FindAllStringSubmatch(html, -1)
	for _, m := range matches {
		inner := m[1]
		pm := validParamTokenRe.FindStringSubmatch(inner)
		if pm == nil {
			issues = append(issues, ValidationIssue{
				Code:    "PLACEHOLDER_INVALID",
				File:    file,
				Message: fmt.Sprintf("unsupported placeholder syntax {{%s}}; only {{param.<key>}} and {{param_json.<key>}} are allowed", strings.TrimSpace(inner)),
			})
			continue
		}
		key := pm[2]
		def, ok := declaredParams[key]
		if !ok {
			issues = append(issues, ValidationIssue{
				Code:    "PLACEHOLDER_UNDECLARED",
				File:    file,
				Message: fmt.Sprintf("placeholder references undeclared parameter %q", key),
			})
			continue
		}
		if def.Sensitive {
			issues = append(issues, ValidationIssue{
				Code:    "PLACEHOLDER_SENSITIVE",
				File:    file,
				Message: fmt.Sprintf("sensitive parameter %q must not be rendered into page HTML", key),
			})
		}
	}

	issues = append(issues, scanPageSecurity(file, html, invariants)...)
	return issues
}

// ValidateRenderedHTML validates final HTML after placeholder substitution and binding injection.
func ValidateRenderedHTML(file, html string, invariants *PageInvariantsSpec) []ValidationIssue {
	issues := make([]ValidationIssue, 0)
	if len([]byte(html)) > MaxPageBytes {
		issues = append(issues, ValidationIssue{
			Code:    "PAGE_TOO_LARGE",
			File:    file,
			Message: fmt.Sprintf("rendered page size %d bytes exceeds limit %d bytes", len([]byte(html)), MaxPageBytes),
		})
	}
	if strings.Contains(html, "{{param.") || strings.Contains(html, "{{param_json.") {
		issues = append(issues, ValidationIssue{
			Code:    "PLACEHOLDER_UNREPLACED",
			File:    file,
			Message: "rendered page still contains unreplaced parameter placeholders",
		})
	}
	if !strings.Contains(html, DefaultBindingName) {
		issues = append(issues, ValidationIssue{
			Code:    "PAGE_BINDINGS_MISSING",
			File:    file,
			Message: fmt.Sprintf("rendered page is missing injected %s", DefaultBindingName),
		})
	}
	issues = append(issues, scanPageSecurity(file, html, invariants)...)
	return issues
}

func scanPageSecurity(file, html string, invariants *PageInvariantsSpec) []ValidationIssue {
	var issues []ValidationIssue
	issues = append(issues, ScanTextForSecretsAndInternalURLs(file, html)...)

	for _, m := range scriptSrcRe.FindAllStringSubmatch(html, -1) {
		src := firstNonEmpty(m[1], m[2], m[3])
		if !isAllowlistedScriptSrc(src) {
			issues = append(issues, ValidationIssue{
				Code:    "EXTERNAL_SCRIPT_FORBIDDEN",
				File:    file,
				Message: fmt.Sprintf("non-allowlisted script src %q is forbidden", src),
			})
		}
	}

	if externalFetchRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "EXTERNAL_FETCH_FORBIDDEN",
			File:    file,
			Message: "external fetch() URL is forbidden; use same-origin /admin/ltapp/ paths only",
		})
	}
	if externalXHRRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "EXTERNAL_XHR_FORBIDDEN",
			File:    file,
			Message: "external XMLHttpRequest URL is forbidden",
		})
	}
	if externalWSRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "EXTERNAL_WS_FORBIDDEN",
			File:    file,
			Message: "external WebSocket URL is forbidden",
		})
	}
	if externalBeaconRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "EXTERNAL_BEACON_FORBIDDEN",
			File:    file,
			Message: "external navigator.sendBeacon URL is forbidden",
		})
	}
	if externalSSEventRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "EXTERNAL_EVENTSOURCE_FORBIDDEN",
			File:    file,
			Message: "external EventSource URL is forbidden",
		})
	}
	for _, m := range formActionRe.FindAllStringSubmatch(html, -1) {
		action := strings.TrimSpace(firstNonEmpty(m[1], m[2], m[3]))
		lower := strings.ToLower(action)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "//") {
			issues = append(issues, ValidationIssue{
				Code:    "EXTERNAL_FORM_ACTION_FORBIDDEN",
				File:    file,
				Message: fmt.Sprintf("external form action %q is forbidden", action),
			})
		}
	}
	if gwDirectCallRe.MatchString(html) || gwLiteralRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "GATEWAY_DIRECT_CALL_FORBIDDEN",
			File:    file,
			Message: "direct /gw/ gateway calls are forbidden inside custom pages; use /admin/ltapp/",
		})
	}
	if docCookieRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "DOCUMENT_COOKIE_FORBIDDEN",
			File:    file,
			Message: "document.cookie access is forbidden inside custom pages",
		})
	}
	if storageSecretRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "STORAGE_SECRET_FORBIDDEN",
			File:    file,
			Message: "reading/storing auth tokens or secrets in localStorage/sessionStorage is forbidden",
		})
	}
	if dangerousProtoRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "DANGEROUS_PROTOCOL_FORBIDDEN",
			File:    file,
			Message: "dangerous URL protocol (javascript:, vbscript:, data:text/html) is forbidden",
		})
	}
	if execHookRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "DYNAMIC_EXEC_FORBIDDEN",
			File:    file,
			Message: "eval() and new Function() are forbidden inside custom pages",
		})
	}

	if invariants != nil && invariants.RequireCredentialsInclude && fetchCallRe.MatchString(html) && !credentialsInclRe.MatchString(html) {
		issues = append(issues, ValidationIssue{
			Code:    "FETCH_CREDENTIALS_REQUIRED",
			File:    file,
			Message: `pages calling fetch() must include credentials: "include"`,
		})
	}
	return issues
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
