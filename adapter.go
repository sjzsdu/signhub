package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// runAdapter signs in one account. Each platform has a native Go
// implementation; no external scripts are involved.
func runAdapter(parent context.Context, acc Account, credentialPath string) AdapterResult {
	if st, err := os.Stat(credentialPath); err != nil || st.IsDir() {
		return AdapterResult{
			Result: "NO_AUTH",
			Report: "该账号还没有登录态，请先连接账号",
			Diag:   map[string]any{"reason": "credential file missing"},
		}
	}
	switch acc.Platform {
	case PlatformDoubao:
		return runDoubaoAdapter(parent, acc, credentialPath)
	case PlatformTrae:
		return runTraeAdapter(parent, credentialPath)
	case PlatformMinimax:
		return runMinimaxAdapter(parent, credentialPath)
	case PlatformCodeBuddy:
		return runCodeBuddyAdapter(parent, credentialPath)
	case PlatformModelscope:
		return runModelscopeAdapter(parent, credentialPath)
	case PlatformJimeng:
		return runJimengAdapter(parent, acc, credentialPath)
	case PlatformKling:
		return runKlingAdapter(parent, acc, credentialPath)
	}
	return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("不支持的平台：%s", acc.Platform)}
}

// truncate shortens text for reports and diagnostics.
func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// diagText renders the adapter diag as readable text for the dashboard.
func diagText(res AdapterResult) string {
	if len(res.Diag) == 0 {
		return ""
	}
	data, err := json.MarshalIndent(res.Diag, "", "  ")
	if err != nil {
		return ""
	}
	return truncate(string(data), 4000)
}

func intPtr(v int) *int { return &v }

// asMap reads a nested object without panicking on a different JSON type.
func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return fmt.Sprintf("%v", t)
	}
	return ""
}

func asFloat(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case float32:
		return float64(t)
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case json.Number:
		f, _ := t.Float64()
		return f
	case string:
		var f float64
		_, _ = fmt.Sscanf(strings.TrimSpace(t), "%g", &f)
		return f
	}
	return 0
}

func asInt(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}
