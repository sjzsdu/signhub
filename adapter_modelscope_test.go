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

func TestModelscopeTodayGrant(t *testing.T) {
	today := beijingDay()
	rows := []modelscopeTx{
		{date: today, rule: "daily_active", amount: 200},
		{date: today, rule: "aliyun_bindlogin", amount: 50},
		{date: today, rule: "expire", amount: 200},              // not a daily rule
		{date: "2026-01-01", rule: "daily_active", amount: 200}, // not today
		{date: today, rule: "daily_active", amount: 0},
	}
	if got := modelscopeTodayGrant(rows, today); got != 250 {
		t.Fatalf("today grant = %d; want 250 (200 daily + 50 aliyun)", got)
	}
	if got := modelscopeTodayGrant(rows, "1999-01-01"); got != 0 {
		t.Fatalf("grant for an empty day = %d; want 0", got)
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
