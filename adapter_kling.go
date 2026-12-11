package main

import (
	"context"
	"os"
	"strings"
)

const klingHomeURL = "https://klingai.com/app"

// klingLoginURL is the page opened for the login capture. KLING_LOGIN_URL can
// point at a region-specific entry when the default does not load.
func klingLoginURL() string {
	if v := strings.TrimSpace(os.Getenv("KLING_LOGIN_URL")); v != "" {
		return v
	}
	return klingHomeURL
}

// runKlingAdapter drives the 可灵 web page in a hidden WebView. 可灵 grants
// its daily inspiration value on login; the adapter claims any visible daily
// reward entry first and otherwise reports the login-granted result.
func runKlingAdapter(parent context.Context, acc Account, credentialPath string) AdapterResult {
	return runWebCheckinAdapter(parent, acc, credentialPath, webCheckinSpec{
		Platform: "可灵",
		URL:      klingHomeURL,
		URLEnv:   "KLING_CHECKIN_URL",
		Title:    "SignHub - 可灵签到",
		Domain:   "klingai.com",
	})
}
