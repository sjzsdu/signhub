package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// integrationFixture points at a local directory holding captured login
// states for the opt-in integration tests. Override it with
// SIGNHUB_FIXTURES; the default keeps test data outside the repository.
func integrationFixture(parts ...string) string {
	root := os.Getenv("SIGNHUB_FIXTURES")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		root = filepath.Join(home, ".config", "SignHub", "fixtures")
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

// TestAdaptersIntegration runs the native adapters against captured
// credentials. It needs the machine's login state, so it only runs with
// SIGNHUB_IT=1.
func TestAdaptersIntegration(t *testing.T) {
	if os.Getenv("SIGNHUB_IT") == "" {
		t.Skip("set SIGNHUB_IT=1 to run the adapter integration test")
	}
	cases := []struct {
		name     string
		platform string
		cred     string
	}{
		{"trae", PlatformTrae, integrationFixture("trae.storage.json")},
		{"minimax", PlatformMinimax, integrationFixture("minimax.auth.json")},
		{"codebuddy", PlatformCodeBuddy, integrationFixture("codebuddy.auth.info")},
		{"qwenwork", PlatformQwenwork, integrationFixture("qwenwork.state.json")},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if _, err := os.Stat(tc.cred); err != nil {
				t.Skipf("credential not available: %v", err)
			}
			res := runAdapter(context.Background(), Account{Platform: tc.platform}, tc.cred)
			t.Logf("result=%s report=%s diag=%s", res.Result, res.Report, diagText(res))
			if res.Result == "" {
				t.Fatal("adapter returned no result")
			}
		})
	}
}
