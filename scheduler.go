package main

import (
	"time"
)

// startScheduler runs all enabled accounts once a day at the configured
// HH:MM. It checks every 30 seconds and records the date so a run is not
// repeated.
func startScheduler(store *Store, signin *SigninService) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			settings := store.Settings()
			if settings.DailyTime != now.Format("15:04") {
				continue
			}
			today := now.Format("2006-01-02")
			if settings.LastRunDate == today {
				continue
			}
			store.MarkRun(today)
			emitNotify("到达定时签到时间 " + settings.DailyTime + "，开始运行全部账号")
			signin.RunAll()
		}
	}()
}
