package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDoneTodayResult 已签到与设备名额被占用的账号都不应再参与当天的运行。
func TestDoneTodayResult(t *testing.T) {
	for _, result := range []string{"OK", "CLAIMED", "ALREADY", "device_limit"} {
		if !doneTodayResult(result) {
			t.Errorf("result %q should be treated as done today", result)
		}
	}
	for _, result := range []string{"ERROR", "NETWORK", "DEVICE_REJECTED", "INACTIVE", "NO_SESSION"} {
		if doneTodayResult(result) {
			t.Errorf("result %q should not be treated as done today", result)
		}
	}
}

// TestDoubaoStatePending 骨架/未就绪状态必须重试，其余状态立即定稿。
func TestDoubaoStatePending(t *testing.T) {
	for _, state := range []string{"missing", "nocard", "nobutton"} {
		if !doubaoStatePending(state) {
			t.Errorf("state %q should be retried", state)
		}
	}
	for _, state := range []string{"already", "claimed", "no_feedback", ""} {
		if doubaoStatePending(state) {
			t.Errorf("state %q should not be retried", state)
		}
	}
}

// TestRunAllIsolation mirrors the dashboard's "run all" against real
// credentials plus one broken account, and checks records are produced for
// every platform while the failure does not stop the others.
func TestRunAllIsolation(t *testing.T) {
	if os.Getenv("SIGNHUB_IT") == "" {
		t.Skip("set SIGNHUB_IT=1 to run the adapter integration test")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	s := newTestStore(t)
	type seed struct {
		name, platform, src string
	}
	seeds := []seed{
		{"a-doubao", PlatformDoubao, integrationFixture("accounts", "b", "doubao.state.json")},
		{"a-trae", PlatformTrae, filepath.Join(home, ".config", "Trae CN", "User", "globalStorage", "storage.json")},
		{"a-minimax", PlatformMinimax, integrationFixture("accounts", "b", "minimax-auth.json")},
		{"broken", PlatformTrae, ""},
	}
	for _, sd := range seeds {
		acc, err := s.Add(sd.name, sd.platform, "")
		if err != nil {
			t.Fatal(err)
		}
		if sd.src == "" {
			if err := writeFile0600(s.CredentialPath(acc), []byte(`{"not":"a credential"}`)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		data, err := os.ReadFile(sd.src)
		if err != nil {
			t.Skipf("credential unavailable: %v", err)
		}
		if err := writeFile0600(s.CredentialPath(acc), data); err != nil {
			t.Fatal(err)
		}
	}

	signin := &SigninService{Store: s}
	records := signin.RunAll()
	if len(records) != len(seeds) {
		t.Fatalf("records = %d, want %d", len(records), len(seeds))
	}
	results := map[string]string{}
	okCount := 0
	for _, rec := range records {
		t.Logf("%s/%s -> %s: %s", rec.AccountName, rec.Platform, rec.Result, rec.Report)
		results[rec.AccountName] = rec.Result
		if isSuccessResult(rec.Result) {
			okCount++
		}
	}
	if okCount < 3 {
		t.Fatalf("successful platforms = %d, want at least 3", okCount)
	}
	if results["broken"] == "" {
		t.Fatal("broken account produced no record")
	}
	if got := len(signin.Today()); got != len(seeds) {
		t.Fatalf("today records = %d, want %d", got, len(seeds))
	}
}
