package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// autosignFixture 指向 autosign 仓库里一份已验证的登录态文件。路径由
// SIGNHUB_AUTOSIGN_DIR（缺省 ~/Codes/autosign）拼出来，因此在没有该仓库的
// 机器上，调用方会走 skip 而不是失败。
func autosignFixture(parts ...string) string {
	return filepath.Join(append([]string{autosignDir()}, parts...)...)
}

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
		{"doubao", PlatformDoubao, autosignFixture("accounts", "b", "doubao.state.json")},
		{"trae", PlatformTrae, filepath.Join(home, ".config", "Trae CN", "User", "globalStorage", "storage.json")},
		{"minimax", PlatformMinimax, autosignFixture("accounts", "b", "minimax-auth.json")},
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
