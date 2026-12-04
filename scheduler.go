package main

import (
	"fmt"
	"time"
)

const (
	// retryInterval is how long to wait before retrying an account whose
	// sign-in did not succeed yet (e.g. Trae's activity is not open).
	retryInterval = 30 * time.Minute
	// retryCutoff stops automatic retries late in the evening.
	retryCutoff = "23:30"
)

// startScheduler runs all enabled accounts once a day at the configured
// HH:MM, then keeps retrying accounts that are still retryable (platform
// activity not open, transient network errors) until they succeed.
func startScheduler(store *Store, signin *SigninService) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			settings := store.Settings()
			today := now.Format("2006-01-02")
			nowHM := now.Format("15:04")

			// Run as soon as the configured time has passed, not only during
			// the exact minute, so launching the app late does not skip a day.
			if settings.LastRunDate != today && nowHM >= settings.DailyTime {
				store.MarkRun(today)
				emitNotify("到达定时签到时间 " + settings.DailyTime + "，开始运行全部账号")
				signin.RunAll()
				continue
			}
			if settings.LastRunDate != today || nowHM >= retryCutoff {
				continue
			}

			latest := latestRecordsByAccount(signin.Today())
			for _, acc := range store.Accounts() {
				if !acc.Enabled || !acc.Connected {
					continue
				}
				rec, ok := latest[acc.ID]
				if !ok || !retryableResult(rec.Result) {
					continue
				}
				if at, err := time.Parse(time.RFC3339, rec.At); err == nil && now.Sub(at) < retryInterval {
					continue
				}
				rec, err := signin.Run(acc.ID)
				if err == nil && (rec.Result == "CLAIMED" || rec.Result == "ALREADY") {
					emitNotify(fmt.Sprintf("%s 自动重试成功：%s", acc.Name, rec.Result))
				}
			}
		}
	}()
}

// retryableResult reports whether a result may succeed later today without
// user action. Credential problems (NO_AUTH / NO_SESSION) are excluded.
func retryableResult(result string) bool {
	switch result {
	case "INACTIVE", "NETWORK", "ERROR", "PENDING":
		return true
	}
	return false
}

// latestRecordsByAccount keeps the newest record per account. Records are
// stored newest-first.
func latestRecordsByAccount(records []SigninRecord) map[string]SigninRecord {
	out := make(map[string]SigninRecord, len(records))
	for _, rec := range records {
		if _, ok := out[rec.AccountID]; !ok {
			out[rec.AccountID] = rec
		}
	}
	return out
}
