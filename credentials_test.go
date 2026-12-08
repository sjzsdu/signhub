package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMiniMaxCredentialCopyAndBackup(t *testing.T) {
	src := integrationFixture("accounts", "b", "minimax-auth.json")
	if _, err := os.Stat(src); err != nil {
		t.Skipf("credential not available: %v", err)
	}
	t.Setenv("SIGNHUB_MINIMAX_AUTH", src)

	dst := filepath.Join(t.TempDir(), "minimax.auth.json")
	if err := copyMinimaxAuth(src, dst); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
	if _, err := readMinimaxRecords(dst); err != nil {
		t.Fatalf("copied credential is not usable: %v", err)
	}

	s := newTestStore(t)
	backups := backupMinimaxAuth(s)
	if len(backups) == 0 {
		t.Fatal("no backup written")
	}
	for _, p := range backups {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("backup %s mode = %o, want 600", p, info.Mode().Perm())
		}
	}
}

func TestMasking(t *testing.T) {
	if got := maskPhone("19270568925"); got != "192****8925" {
		t.Fatalf("maskPhone = %q", got)
	}
	if got := maskPhone("123"); got != "" {
		t.Fatalf("maskPhone short = %q", got)
	}
	if got := maskEmail("alice@example.com"); got != "al***@example.com" {
		t.Fatalf("maskEmail = %q", got)
	}
}

func TestResolveMinimaxProfile(t *testing.T) {
	if os.Getenv("SIGNHUB_IT") == "" {
		t.Skip("set SIGNHUB_IT=1 to call the MiniMax user-info API")
	}
	src := integrationFixture("accounts", "b", "minimax-auth.json")
	if _, err := os.Stat(src); err != nil {
		t.Skipf("credential not available: %v", err)
	}
	p, err := resolveMinimaxProfile(src)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name == "" && p.Phone == "" {
		t.Fatalf("profile has no name or phone: %+v", p)
	}
	if id := identifierFromProfile(p); id == "" {
		t.Fatalf("identifier not derived: %+v", p)
	}
}
