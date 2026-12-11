package main

import (
	"net/http"
	"testing"
)

func TestModelscopeLoggedIn(t *testing.T) {
	unauthorized := httpJSONResponse{Status: http.StatusUnauthorized, Body: map[string]any{
		"Code": float64(10019901001), "Message": "禁止访问", "Success": false,
	}}
	if ok, _ := modelscopeLoggedIn(unauthorized); ok {
		t.Fatal("401 must not be treated as logged in")
	}
	loggedIn := httpJSONResponse{Status: 200, Body: map[string]any{
		"Code": float64(0), "Success": true, "Data": map[string]any{"Name": "demo"},
	}}
	if ok, reason := modelscopeLoggedIn(loggedIn); !ok {
		t.Fatalf("valid envelope rejected: %s", reason)
	}
	failed := httpJSONResponse{Status: 200, Body: map[string]any{
		"code": "InvalidAuthentication", "message": "authentication required",
	}}
	if ok, _ := modelscopeLoggedIn(failed); ok {
		t.Fatal("explicit auth error must not be treated as logged in")
	}
}

func TestModelscopeNewEarn(t *testing.T) {
	before := []modelscopeTx{{key: "a", rule: "daily_active", kind: "EARN", amount: 200}}
	after := append(append([]modelscopeTx{}, before...), modelscopeTx{key: "b", rule: "daily_active", kind: "EARN", amount: 200})
	if !modelscopeHasNewDaily(before, after) {
		t.Fatal("a new daily_active entry must be detected")
	}
	if earned, ok := modelscopeNewEarn(before, after); !ok || earned != 200 {
		t.Fatalf("earned = %d, %v; want 200, true", earned, ok)
	}
	if modelscopeHasNewDaily(after, after) {
		t.Fatal("no new entry must not be reported as a claim")
	}
}

func TestModelscopeBalance(t *testing.T) {
	if n, ok := modelscopeBalanceValue(map[string]any{"data": float64(42)}); !ok || n != 42 {
		t.Fatalf("balance = %d, %v; want 42, true", n, ok)
	}
	if n, ok := modelscopeBalanceValue(map[string]any{"Data": map[string]any{"balance": float64(7)}}); !ok || n != 7 {
		t.Fatalf("balance = %d, %v; want 7, true", n, ok)
	}
	if _, ok := modelscopeBalanceValue(map[string]any{}); ok {
		t.Fatal("missing balance must report ok=false")
	}
}

func TestStorageStateCookieHeader(t *testing.T) {
	state := storageState{Cookies: []stateCookie{
		{Name: "m_session_id", Value: "ms-1", Domain: ".modelscope.cn"},
		{Name: "other", Value: "x", Domain: ".example.com"},
	}}
	if got := storageStateCookieHeader(state, "modelscope.cn", "m_session_id"); got != "m_session_id=ms-1" {
		t.Fatalf("header = %q", got)
	}
	if got := storageStateCookieHeader(state, "modelscope.cn", "missing"); got != "" {
		t.Fatalf("header = %q; want empty when required cookie is absent", got)
	}
}
