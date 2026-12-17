package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// UI events. The frontend subscribes to these to refresh without polling.
var (
	accountChanged  = mygo.NewEvent[Account]("accountChanged")
	signinCompleted = mygo.NewEvent[SigninRecord]("signinCompleted")
	notifyUser      = mygo.NewEvent[string]("notify")
)

var (
	uiMu    sync.RWMutex
	mainWin *mygo.Window
)

func setMainWindow(w *mygo.Window) {
	uiMu.Lock()
	mainWin = w
	uiMu.Unlock()
}

func emitAccount(acc Account) {
	uiMu.RLock()
	w := mainWin
	uiMu.RUnlock()
	if w != nil {
		_ = accountChanged.Emit(w, acc)
	}
}

func emitRecord(rec SigninRecord) {
	uiMu.RLock()
	w := mainWin
	uiMu.RUnlock()
	if w != nil {
		_ = signinCompleted.Emit(w, rec)
	}
}

func emitNotify(msg string) {
	uiMu.RLock()
	w := mainWin
	uiMu.RUnlock()
	if w != nil {
		_ = notifyUser.Emit(w, msg)
	}
}

// AccountService manages accounts and their login state.
type AccountService struct {
	Store *Store
}

// List returns all accounts.
func (a *AccountService) List() []Account {
	return a.Store.Accounts()
}

// Platforms returns the supported platforms for the add-account picker.
func (a *AccountService) Platforms() []PlatformInfo {
	return Platforms
}

// Create adds an account, optionally linked to a local contact identity.
// Call Connect to obtain its login state.
func (a *AccountService) Create(name, platform, contactID string) (Account, error) {
	name = strings.TrimSpace(name)
	if contactID != "" {
		contact, ok := a.Store.GetContact(contactID)
		if !ok {
			return Account{}, errors.New("关联身份不存在")
		}
		if name == "" {
			name = platformName(platform) + "-" + contactLabel(contact)
		}
	}
	acc, err := a.Store.Add(name, platform, contactID)
	if err != nil {
		return Account{}, err
	}
	emitAccount(acc)
	return acc, nil
}

// Connect starts the platform-specific login/capture flow for an account.
func (a *AccountService) Connect(id string) (string, error) {
	acc, ok := a.Store.Get(id)
	if !ok {
		return "", errors.New("账号不存在")
	}
	return a.connect(acc)
}

// ConnectFresh is used by the "renew" action: it skips reusing any local
// login state and always starts a fresh authorization.
func (a *AccountService) ConnectFresh(id string) (string, error) {
	acc, ok := a.Store.Get(id)
	if !ok {
		return "", errors.New("账号不存在")
	}
	return a.connectFresh(acc)
}

// ImportCredential lets the user pick a login-state JSON file for an
// account when automatic discovery cannot find one.
func (a *AccountService) ImportCredential(id string) (string, error) {
	acc, ok := a.Store.Get(id)
	if !ok {
		return "", errors.New("账号不存在")
	}
	return a.importCredential(acc)
}

// Delete removes an account and its credentials.
func (a *AccountService) Delete(id string) error {
	if err := a.Store.Remove(id); err != nil {
		return err
	}
	emitNotify("账号已删除")
	return nil
}

// SetEnabled toggles whether the account takes part in scheduled runs.
func (a *AccountService) SetEnabled(id string, enabled bool) (Account, error) {
	acc, ok := a.Store.Get(id)
	if !ok {
		return Account{}, errors.New("账号不存在")
	}
	acc.Enabled = enabled
	acc, err := a.Store.Update(acc)
	if err != nil {
		return Account{}, err
	}
	emitAccount(acc)
	return acc, nil
}

// UpdateAlias renames the account alias. The alias is the fallback display
// name when the platform does not expose a profile.
func (a *AccountService) UpdateAlias(id, alias string) (Account, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return Account{}, errors.New("账号别名不能为空")
	}
	acc, ok := a.Store.Get(id)
	if !ok {
		return Account{}, errors.New("账号不存在")
	}
	acc.Name = alias
	acc, err := a.Store.Update(acc)
	if err != nil {
		return Account{}, err
	}
	emitAccount(acc)
	return acc, nil
}

// RefreshProfile re-reads nickname/phone/email from the platform.
func (a *AccountService) RefreshProfile(id string) (Account, error) {
	return a.refreshProfile(id)
}

// GetSettings returns the persisted preferences.
func (a *AccountService) GetSettings() Settings {
	return a.Store.Settings()
}

// SetDailyTime stores the daily run time in HH:MM.
func (a *AccountService) SetDailyTime(value string) (Settings, error) {
	st, err := a.Store.SetDailyTime(value)
	if err != nil {
		return Settings{}, err
	}
	emitNotify("每日签到时间已设为 " + st.DailyTime)
	return st, nil
}

// SigninService runs sign-in adapters and keeps the history.
type SigninService struct {
	Store *Store
}

// Run signs in one account and records the result.
func (s *SigninService) Run(id string) (SigninRecord, error) {
	acc, ok := s.Store.Get(id)
	if !ok {
		return SigninRecord{}, errors.New("账号不存在")
	}
	rec := s.runOne(acc)
	s.applyResult(acc, rec)
	emitRecord(rec)
	return rec, nil
}

// RunAll signs in every enabled account that has not already succeeded
// today. Accounts already signed in (CLAIMED/ALREADY/OK) are skipped so a
// second "run all" does not redo them. One failure does not stop the rest;
// at most two adapters run at once.
func (s *SigninService) RunAll() []SigninRecord {
	todayByAccount := TodayRecordsByAccount(s.Today())
	var pending []Account
	skipped := 0
	for _, acc := range s.Store.Accounts() {
		if !acc.Enabled {
			continue
		}
		if rec, ok := todayByAccount[acc.ID]; ok && doneTodayResult(rec.Result) {
			skipped++
			continue
		}
		pending = append(pending, acc)
	}
	if len(pending) == 0 {
		if skipped > 0 {
			emitNotify("所有启用账号今日都已签到，无需重复运行")
		} else {
			emitNotify("没有启用中的账号")
		}
		return []SigninRecord{}
	}
	results := make([]SigninRecord, len(pending))
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i, acc := range pending {
		wg.Add(1)
		go func(i int, acc Account) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = s.runOne(acc)
			rec := results[i]
			s.applyResult(acc, rec)
			emitRecord(rec)
		}(i, acc)
	}
	wg.Wait()
	emitNotify(fmt.Sprintf("运行全部完成：签到 %d 个账号（跳过 %d 个今日已完成）", len(pending), skipped))
	return results
}

// Today returns today's records, newest first.
func (s *SigninService) Today() []SigninRecord {
	today := time.Now().Format("2006-01-02")
	out := []SigninRecord{}
	for _, rec := range s.Store.Records() {
		if rec.Date == today {
			out = append(out, rec)
		}
	}
	return out
}

// History returns the newest records, at most limit.
func (s *SigninService) History(limit int) []SigninRecord {
	records := s.Store.Records()
	if limit <= 0 || limit > len(records) {
		limit = len(records)
	}
	return records[:limit]
}

func (s *SigninService) runOne(acc Account) SigninRecord {
	start := time.Now()
	ctx := context.Background()
	res := runAdapter(ctx, acc, s.Store.CredentialPath(acc))
	now := time.Now()
	rec := SigninRecord{
		ID:          newID(),
		AccountID:   acc.ID,
		AccountName: accountLabel(acc),
		Platform:    acc.Platform,
		Date:        now.Format("2006-01-02"),
		Result:      strings.ToUpper(res.Result),
		Report:      res.Report,
		Diag:        diagText(res),
		At:          now.Format(time.RFC3339),
		DurationMs:  int(now.Sub(start) / time.Millisecond),
	}
	if res.Balance != nil {
		rec.Balance = *res.Balance
		rec.HasBalance = true
	}
	if res.Credits != nil {
		switch acc.Platform {
		case PlatformTrae:
			// Trae reports the current total; the amount earned by this run is
			// computed by the adapter from the pre-claim status.
			rec.Balance = *res.Credits
			rec.HasBalance = true
		case PlatformCodeBuddy:
			// CodeBuddy reports the current total ("当前积分").
			rec.Balance = *res.Credits
			rec.HasBalance = true
			if strings.EqualFold(res.Result, "CLAIMED") && acc.HasBalance && *res.Credits > acc.Balance {
				rec.Credits = *res.Credits - acc.Balance
				rec.HasCredits = true
			}
		default:
			// Doubao, MiniMax and the web-checkin platforms report what
			// today's sign-in awarded.
			rec.Credits = *res.Credits
			rec.HasCredits = true
		}
	}
	// An explicit earned amount wins over the balance difference.
	if res.Earned != nil && *res.Earned > 0 {
		rec.Credits = *res.Earned
		rec.HasCredits = true
	}
	return s.Store.AddRecord(rec)
}

// applyResult persists the side effects of a run: renewed balance and the
// renewal flag, so the dashboard reflects them immediately.
func (s *SigninService) applyResult(acc Account, rec SigninRecord) {
	// Re-read so increments written by AddRecord (e.g. EarnedCredits) are
	// not clobbered by the pre-run snapshot.
	if fresh, ok := s.Store.Get(acc.ID); ok {
		acc = fresh
	}
	changed := false
	if rec.HasBalance && (!acc.HasBalance || acc.Balance != rec.Balance) {
		acc.Balance = rec.Balance
		acc.HasBalance = true
		changed = true
	}
	if strings.EqualFold(rec.Result, "NO_AUTH") || strings.EqualFold(rec.Result, "NO_SESSION") {
		if !acc.NeedsRenewal || acc.LastError != rec.Report {
			acc.NeedsRenewal = true
			acc.LastError = rec.Report
			changed = true
		}
	} else if isSuccessResult(rec.Result) && (acc.NeedsRenewal || acc.LastError != "") {
		acc.NeedsRenewal = false
		acc.LastError = ""
		changed = true
	}
	if !changed {
		return
	}
	if updated, err := s.Store.Update(acc); err == nil {
		emitAccount(updated)
	}
}

func isSuccessResult(result string) bool {
	switch strings.ToUpper(result) {
	case "OK", "CLAIMED", "ALREADY":
		return true
	}
	return false
}

// doneTodayResult reports whether no further run can change today's outcome.
// DEVICE_LIMIT means another account already used this device's daily quota,
// which cannot be undone until the next day.
func doneTodayResult(result string) bool {
	return isSuccessResult(result) || strings.EqualFold(result, "DEVICE_LIMIT")
}

// TodayRecordsByAccount indexes today's newest record per account.
func TodayRecordsByAccount(records []SigninRecord) map[string]SigninRecord {
	out := map[string]SigninRecord{}
	for _, rec := range records {
		if _, ok := out[rec.AccountID]; !ok {
			out[rec.AccountID] = rec
		}
	}
	return out
}
