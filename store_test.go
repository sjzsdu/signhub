package main

import (
	"os"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "accounts"), 0o700); err != nil {
		t.Fatal(err)
	}
	return &Store{dir: dir, settings: Settings{DailyTime: "09:00"}}
}

func TestStoreCredentialPermissionsAndIsolation(t *testing.T) {
	s := newTestStore(t)
	a, err := s.Add("a", PlatformDoubao)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Add("b", PlatformDoubao)
	if err != nil {
		t.Fatal(err)
	}
	pathA, pathB := s.CredentialPath(a), s.CredentialPath(b)
	if pathA == pathB {
		t.Fatalf("two accounts share credential path %q", pathA)
	}
	if err := writeFile0600(pathA, []byte(`{"cookies":[]}`)); err != nil {
		t.Fatal(err)
	}
	if err := writeFile0600(pathB, []byte(`{"cookies":[]}`)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{pathA, pathB} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %o, want 600", p, info.Mode().Perm())
		}
	}
	if err := s.Remove(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pathB); !os.IsNotExist(err) {
		t.Fatalf("credential of removed account still exists: %v", err)
	}
	if _, err := os.Stat(pathA); err != nil {
		t.Fatalf("credential of remaining account is gone: %v", err)
	}
}

func TestStoreRecordsAndSettings(t *testing.T) {
	s := newTestStore(t)
	rec := s.AddRecord(SigninRecord{AccountID: "a", Result: "OK", Date: "2026-12-03"})
	if rec.ID == "" {
		t.Fatal("record ID is empty")
	}
	if got := len(s.Records()); got != 1 {
		t.Fatalf("records = %d, want 1", got)
	}
	if _, err := s.SetDailyTime("25:00"); err == nil {
		t.Fatal("invalid time accepted")
	}
	if _, err := s.SetDailyTime("07:30"); err != nil {
		t.Fatal(err)
	}
	if got := s.Settings().DailyTime; got != "07:30" {
		t.Fatalf("daily time = %q", got)
	}
}

func TestParseAdapterResult(t *testing.T) {
	out := "some log\n{\"result\":\"ALREADY\",\"report\":\"今日已签\",\"diag\":{\"k\":1}}\n"
	res, ok := parseAdapterResult(out)
	if !ok || res.Result != "ALREADY" || res.Report != "今日已签" {
		t.Fatalf("parsed %+v ok=%v", res, ok)
	}
	if _, ok := parseAdapterResult("no json here"); ok {
		t.Fatal("unexpected parse success")
	}
}

func TestStoreEarnedCreditsAccumulate(t *testing.T) {
	s := newTestStore(t)
	acc, err := s.Add("a", PlatformDoubao)
	if err != nil {
		t.Fatal(err)
	}
	s.AddRecord(SigninRecord{AccountID: acc.ID, Result: "ALREADY", Credits: 200, HasCredits: true})
	s.AddRecord(SigninRecord{AccountID: acc.ID, Result: "CLAIMED", Credits: 200, HasCredits: true})
	s.AddRecord(SigninRecord{AccountID: acc.ID, Result: "CLAIMED", Credits: 100, HasCredits: true})
	got, _ := s.Get(acc.ID)
	if got.EarnedCredits != 300 {
		t.Fatalf("earnedCredits = %d, want 300", got.EarnedCredits)
	}

	// Stores created before the field existed are seeded from history.
	legacy := &Store{dir: s.Dir(), accounts: []Account{acc}, records: s.Records()}
	if !legacy.backfillEarnedCredits() {
		t.Fatal("expected backfill to change accounts")
	}
	if legacy.accounts[0].EarnedCredits != 300 {
		t.Fatalf("backfilled earnedCredits = %d, want 300", legacy.accounts[0].EarnedCredits)
	}
}
