package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestAdaptersIntegration runs the real autosign scripts against captured
// credentials. It needs the machine's login state, so it only runs with
// SIGNHUB_IT=1.
func TestAdaptersIntegration(t *testing.T) {
	if os.Getenv("SIGNHUB_IT") == "" {
		t.Skip("set SIGNHUB_IT=1 to run the adapter integration test")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		platform string
		cred     string
	}{
		{"doubao", PlatformDoubao, "/home/sjz/Codes/autosign/accounts/b/doubao.state.json"},
		{"trae", PlatformTrae, filepath.Join(home, ".config", "Trae CN", "User", "globalStorage", "storage.json")},
		{"minimax", PlatformMinimax, "/home/sjz/Codes/autosign/accounts/b/minimax-auth.json"},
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
