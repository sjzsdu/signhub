package main

import "context"

const jimengHomeURL = "https://jimeng.jianying.com/ai-tool/home"

// runJimengAdapter drives the 即梦 web page in a hidden WebView. 即梦 grants
// its daily reward on login; the adapter still looks for a manual check-in
// entry (task center) first and falls back to the login-granted result.
func runJimengAdapter(parent context.Context, acc Account, credentialPath string) AdapterResult {
	return runWebCheckinAdapter(parent, acc, credentialPath, webCheckinSpec{
		Platform: "即梦",
		URL:      jimengHomeURL,
		URLEnv:   "JIMENG_CHECKIN_URL",
		Title:    "SignHub - 即梦签到",
		Domain:   "jianying.com",
	})
}
