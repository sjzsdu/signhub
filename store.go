package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// Store persists accounts, sign-in records and settings as JSON files in
// the per-user data directory. Credential files are stored per account
// under accounts/<id>/ with mode 0600.
type Store struct {
	mu       sync.Mutex
	dir      string
	accounts []Account
	records  []SigninRecord
	settings Settings
}

// OpenStore loads the saved state from <userData>.
func OpenStore() (*Store, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "accounts"), 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, settings: Settings{DailyTime: "09:00"}}
	if err := readJSON(filepath.Join(dir, "accounts.json"), &s.accounts); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(dir, "records.json"), &s.records); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(dir, "settings.json"), &s.settings); err != nil {
		return nil, err
	}
	if s.settings.DailyTime == "" {
		s.settings.DailyTime = "09:00"
	}
	if s.backfillEarnedCredits() {
		_ = s.saveAccountsLocked()
	}
	return s, nil
}

// backfillEarnedCredits seeds the cumulative counter from historic records
// for stores created before the field existed.
func (s *Store) backfillEarnedCredits() bool {
	sums := map[string]int{}
	for _, rec := range s.records {
		if strings.EqualFold(rec.Result, "CLAIMED") && rec.HasCredits && rec.Credits > 0 {
			sums[rec.AccountID] += rec.Credits
		}
	}
	changed := false
	for i := range s.accounts {
		acc := &s.accounts[i]
		if acc.EarnedCredits == 0 && sums[acc.ID] > 0 {
			acc.EarnedCredits = sums[acc.ID]
			changed = true
		}
	}
	return changed
}

// Dir returns the user data directory.
func (s *Store) Dir() string { return s.dir }

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile0600(path, data)
}

func writeFile0600(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) saveAccountsLocked() error {
	return writeJSON(filepath.Join(s.dir, "accounts.json"), s.accounts)
}

func (s *Store) saveRecordsLocked() error {
	return writeJSON(filepath.Join(s.dir, "records.json"), s.records)
}

func (s *Store) saveSettingsLocked() error {
	return writeJSON(filepath.Join(s.dir, "settings.json"), s.settings)
}

// Accounts returns a copy of all accounts.
func (s *Store) Accounts() []Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Account, len(s.accounts))
	copy(out, s.accounts)
	return out
}

// Get returns the account with id.
func (s *Store) Get(id string) (Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.accounts {
		if a.ID == id {
			return a, true
		}
	}
	return Account{}, false
}

// Add creates an account with a unique id derived from its name.
func (s *Store) Add(name, platform string) (Account, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Account{}, errors.New("账号别名不能为空")
	}
	if !validPlatform(platform) {
		return Account{}, fmt.Errorf("不支持的平台：%s", platform)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := uniqueID(s.accounts, slugify(name))
	now := time.Now().Format(time.RFC3339)
	acc := Account{
		ID:             id,
		Name:           name,
		Platform:       platform,
		Enabled:        true,
		CredentialFile: filepath.Join("accounts", id, credentialName(platform)),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := os.MkdirAll(filepath.Join(s.dir, "accounts", id), 0o700); err != nil {
		return Account{}, err
	}
	s.accounts = append(s.accounts, acc)
	if err := s.saveAccountsLocked(); err != nil {
		return Account{}, err
	}
	return acc, nil
}

// Update replaces an account and persists the list.
func (s *Store) Update(acc Account) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.accounts {
		if s.accounts[i].ID == acc.ID {
			acc.UpdatedAt = time.Now().Format(time.RFC3339)
			s.accounts[i] = acc
			return acc, s.saveAccountsLocked()
		}
	}
	return Account{}, errors.New("账号不存在")
}

// Remove deletes an account record and its credential directory.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("账号不存在")
	}
	s.accounts = append(s.accounts[:idx], s.accounts[idx+1:]...)
	dir := filepath.Join(s.dir, "accounts", id)
	root := filepath.Join(s.dir, "accounts")
	if rel, err := filepath.Rel(root, dir); err != nil || strings.HasPrefix(rel, "..") {
		return errors.New("非法账号目录")
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return s.saveAccountsLocked()
}

// AddRecord prepends a record and keeps the newest 500.
func (s *Store) AddRecord(rec SigninRecord) SigninRecord {
	if rec.ID == "" {
		rec.ID = newID()
	}
	if rec.At == "" {
		rec.At = time.Now().Format(time.RFC3339)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append([]SigninRecord{rec}, s.records...)
	if len(s.records) > 500 {
		s.records = s.records[:500]
	}
	if strings.EqualFold(rec.Result, "CLAIMED") && rec.HasCredits && rec.Credits > 0 {
		for i := range s.accounts {
			if s.accounts[i].ID == rec.AccountID {
				s.accounts[i].EarnedCredits += rec.Credits
				_ = s.saveAccountsLocked()
				break
			}
		}
	}
	_ = s.saveRecordsLocked()
	return rec
}

// Records returns all records, newest first.
func (s *Store) Records() []SigninRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SigninRecord, len(s.records))
	copy(out, s.records)
	return out
}

// Settings returns the stored settings.
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SetDailyTime validates and stores the daily HH:MM time.
func (s *Store) SetDailyTime(value string) (Settings, error) {
	if _, err := time.Parse("15:04", value); err != nil {
		return Settings{}, fmt.Errorf("时间格式应为 HH:MM：%s", value)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.DailyTime = value
	return s.settings, s.saveSettingsLocked()
}

// MarkRun records that the daily run happened on date (YYYY-MM-DD).
func (s *Store) MarkRun(date string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.LastRunDate = date
	_ = s.saveSettingsLocked()
}

// CredentialPath returns the absolute path of an account's credential file.
func (s *Store) CredentialPath(acc Account) string {
	return filepath.Join(s.dir, acc.CredentialFile)
}

// BackupDir returns where imported credential backups are written.
func (s *Store) BackupDir() string {
	return filepath.Join(s.dir, "backups")
}

func credentialName(platform string) string {
	switch platform {
	case PlatformDoubao:
		return "doubao.cookies.json"
	case PlatformTrae:
		return "trae.storage.json"
	case PlatformMinimax:
		return "minimax.auth.json"
	case PlatformCodeBuddy:
		return "codebuddy.auth.info"
	case PlatformModelscope:
		return "modelscope.cookies.json"
	case PlatformJimeng:
		return "jimeng.cookies.json"
	case PlatformKling:
		return "kling.cookies.json"
	}
	return "credential.json"
}

func validPlatform(p string) bool {
	for _, info := range Platforms {
		if info.ID == p {
			return true
		}
	}
	return false
}

func platformName(p string) string {
	for _, info := range Platforms {
		if info.ID == p {
			return info.Name
		}
	}
	return p
}

func slugify(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "acc"
	}
	return b.String()
}

func uniqueID(accounts []Account, base string) string {
	taken := func(id string) bool {
		for _, a := range accounts {
			if a.ID == id {
				return true
			}
		}
		return false
	}
	if !taken(base) {
		return base
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s-%d", base, i)
		if !taken(id) {
			return id
		}
	}
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
