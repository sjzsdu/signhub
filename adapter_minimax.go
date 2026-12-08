package main

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	minimaxSignSalt        = "I*7Cf%WZ#S&%1RlZJ&C2"
	minimaxOAuthClientID   = "mcode-public"
	minimaxOAuthScope      = "agent.default"
	minimaxOAuthAudience   = "agent-backend"
	minimaxRefreshMarginMs = 120 * 1000
	minimaxRequestTimeout  = 15 * time.Second
	minimaxUserInfoPath    = "/v1/api/user/info"
	minimaxStatusPath      = "/minimax-cloud/api/v1/signin/status"
	minimaxClaimPath       = "/minimax-cloud/api/v1/signin/claim"
)

type minimaxAuth struct {
	token  string
	region string
	file   string
	key    string
	doc    map[string]any
	record map[string]any
}

func runMinimaxAdapter(parent context.Context, credentialPath string) AdapterResult {
	return minimaxSignin(parent, credentialPath, true)
}

// minimaxStatusCheck is the read-only variant used when importing a
// credential, so verification never claims points as a side effect.
func minimaxStatusCheck(parent context.Context, credentialPath string) AdapterResult {
	return minimaxSignin(parent, credentialPath, false)
}

func minimaxSignin(parent context.Context, credentialPath string, claim bool) AdapterResult {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()

	auth, code, report := loadMinimaxAuth(ctx, credentialPath)
	if code != "" {
		res := AdapterResult{Result: code, Report: report, Diag: map[string]any{"auth_file": credentialPath}}
		return res
	}
	diag := map[string]any{"auth_file": auth.file, "user_id_set": false}

	userID, code, report := minimaxFetchUserID(ctx, auth)
	if code != "" {
		return AdapterResult{Result: code, Report: report, Diag: diag}
	}
	diag["user_id_set"] = true

	status, body, err := minimaxCall(ctx, auth, minimaxStatusPath, nil, userID, "web", true)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "网络不可达，签到跳过（" + err.Error() + "）", Diag: diag}
	}
	if status == 401 || status == 403 {
		return AdapterResult{Result: "NO_SESSION", Report: fmt.Sprintf("mcode 登录态已失效（HTTP %d），请重新执行 mcode login", status), Diag: diag}
	}
	baseResp := asMap(body["base_resp"])
	if status != 200 || asFloat(baseResp["status_code"]) != 0 {
		msg := asString(baseResp["status_msg"])
		if msg == "" {
			raw, _ := json.Marshal(body)
			msg = string(raw)
		}
		return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("签到状态接口异常：%s（HTTP %d）", truncate(msg, 160), status), Diag: diag}
	}

	data := asMap(body["data"])
	st, hasStatus, pts, streak := minimaxPanel(data)
	if hasStatus {
		diag["today_status"] = st
	}

	switch {
	case hasStatus && st == 3:
		report := "今日已签到"
		if streak > 0 {
			report += fmt.Sprintf("（连续 %d 天）", streak)
		}
		return AdapterResult{Result: "ALREADY", Report: report, Credits: minimaxCredits(pts), Diag: diag}
	case !hasStatus:
		return AdapterResult{Result: "INACTIVE", Report: "MiniMax 签到面板不可用", Diag: diag}
	case st != 2:
		return AdapterResult{Result: "PENDING", Report: fmt.Sprintf("今日暂不可领取（面板状态 %d）", st), Credits: minimaxCredits(pts), Diag: diag}
	}
	if !claim {
		report := fmt.Sprintf("今日未签到，可领 %s 积分", pts)
		if streak > 0 {
			report += fmt.Sprintf("（连续 %d 天）", streak)
		}
		return AdapterResult{Result: "PENDING", Report: report, Credits: minimaxCredits(pts), Diag: diag}
	}

	ccode, cbody, err := minimaxCall(ctx, auth, minimaxClaimPath, map[string]any{}, userID, "web", true)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "领取请求未能送达，下次自动重试", Diag: diag}
	}
	if ccode == 401 || ccode == 403 {
		return AdapterResult{Result: "NO_SESSION", Report: fmt.Sprintf("mcode 登录态已失效（HTTP %d），请重新执行 mcode login", ccode), Diag: diag}
	}
	cbase := asMap(cbody["base_resp"])
	if ccode == 200 && asFloat(cbase["status_code"]) == 0 {
		cdata := asMap(cbody["data"])
		got := asString(cdata["points"])
		if got == "" {
			got = asString(cdata["claim_points"])
		}
		if got == "" {
			got = pts
		}
		out := AdapterResult{Result: "CLAIMED", Report: "签到成功，领取 " + got + " 积分", Diag: diag}
		out.Credits = minimaxCredits(got)
		return out
	}
	msg := asString(cbase["status_msg"])
	if msg == "" {
		raw, _ := json.Marshal(cbody)
		msg = string(raw)
	}
	lower := strings.ToLower(msg)
	if strings.Contains(msg, "已签到") || strings.Contains(msg, "已领取") || strings.Contains(lower, "already") {
		return AdapterResult{Result: "ALREADY", Report: "今日已签到", Diag: diag}
	}
	return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("领取失败：%s（HTTP %d）", truncate(msg, 160), ccode), Diag: diag}
}

// loadMinimaxAuth reads the credential, refreshing the access token with the
// refresh token when it is about to expire.
func loadMinimaxAuth(ctx context.Context, credentialPath string) (minimaxAuth, string, string) {
	data, err := os.ReadFile(credentialPath)
	if err != nil {
		return minimaxAuth{}, "NO_AUTH", "读取 mcode 登录态失败，请重新登录 MiniMax"
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return minimaxAuth{}, "NO_AUTH", "mcode 登录态文件不是有效 JSON，请重新登录 MiniMax"
	}
	records := asMap(doc["records"])
	auth := minimaxAuth{file: credentialPath, doc: doc}
	bestExpiry := float64(-1)
	for key, value := range records {
		rec := asMap(value)
		token := strings.TrimSpace(asString(rec["accessToken"]))
		if token == "" {
			continue
		}
		expiry := asFloat(rec["expiresAtMs"])
		if auth.token == "" || expiry >= bestExpiry {
			auth.token, auth.key, auth.record, bestExpiry = token, key, rec, expiry
		}
	}
	if auth.token == "" {
		return minimaxAuth{}, "NO_AUTH", "mcode 登录态里没有 accessToken，请重新登录 MiniMax"
	}
	auth.region = strings.TrimSpace(asString(doc["region"]))
	if auth.region == "" {
		auth.region = minimaxRegionFromPath(credentialPath)
	}
	now := float64(time.Now().UnixMilli())
	if bestExpiry > 0 && bestExpiry <= now+minimaxRefreshMarginMs {
		token, err := minimaxRefreshAuth(ctx, &auth)
		if err != nil {
			return minimaxAuth{}, "NO_SESSION", err.Error()
		}
		auth.token = token
	}
	return auth, "", ""
}

func minimaxRegionFromPath(path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for _, part := range parts {
		if part == "en" {
			return "en"
		}
	}
	return "cn"
}

func minimaxRefreshAuth(ctx context.Context, auth *minimaxAuth) (string, error) {
	refreshToken := strings.TrimSpace(asString(auth.record["refreshToken"]))
	if refreshToken == "" {
		return "", errors.New("mcode 登录态里没有 refreshToken，请重新登录 MiniMax")
	}
	endpoint := strings.TrimSpace(os.Getenv("MINIMAX_OAUTH_TOKEN_ENDPOINT"))
	if endpoint == "" {
		if auth.region == "en" {
			endpoint = "https://account.minimax.io/oauth2/token"
		} else {
			endpoint = "https://account.minimax.cn/oauth2/token"
		}
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", minimaxOAuthClientID)
	form.Set("scope", minimaxOAuthScope)
	form.Set("audience", minimaxOAuthAudience)

	resp, err := doJSONRequest(ctx, "POST", endpoint, map[string]string{
		"Accept":       "application/json",
		"Content-Type": "application/x-www-form-urlencoded",
		"User-Agent":   "MiniMaxCode",
	}, []byte(form.Encode()), minimaxRequestTimeout)
	if err != nil {
		return "", fmt.Errorf("mcode 登录态自动续期失败（%s），下次重试", err.Error())
	}
	if resp.Status != 200 {
		errText := asString(resp.Body["error"])
		return "", fmt.Errorf("mcode 登录态自动续期失败（HTTP %d %s），请重新登录 MiniMax", resp.Status, errText)
	}
	token := strings.TrimSpace(asString(resp.Body["access_token"]))
	expiresIn, _ := asInt(resp.Body["expires_in"])
	if token == "" || expiresIn <= 0 {
		return "", errors.New("mcode 登录态自动续期失败（响应缺少 access_token/expires_in）")
	}
	newRefresh := strings.TrimSpace(asString(resp.Body["refresh_token"]))
	if newRefresh == "" {
		newRefresh = refreshToken
	}
	auth.record["accessToken"] = token
	auth.record["refreshToken"] = newRefresh
	if strings.EqualFold(asString(resp.Body["token_type"]), "bearer") {
		auth.record["tokenType"] = "Bearer"
	}
	auth.record["expiresAtMs"] = float64(time.Now().UnixMilli() + int64(expiresIn)*1000)
	if records := asMap(auth.doc["records"]); records != nil {
		records[auth.key] = auth.record
	}
	if data, err := json.MarshalIndent(auth.doc, "", "  "); err == nil {
		_ = writeFile0600(auth.file, data)
	}
	return token, nil
}

func minimaxFetchUserID(ctx context.Context, auth minimaxAuth) (string, string, string) {
	status, body, err := minimaxCall(ctx, auth, minimaxUserInfoPath, nil, "0", "mcode", false)
	if err != nil {
		return "", "NETWORK", "网络不可达，签到跳过（" + err.Error() + "）"
	}
	if status == 401 || status == 403 {
		return "", "NO_SESSION", fmt.Sprintf("mcode 登录态已失效（HTTP %d），请重新登录 MiniMax", status)
	}
	if status != 200 {
		return "", "ERROR", fmt.Sprintf("账号信息接口异常（HTTP %d）", status)
	}
	info := asMap(asMap(body["data"])["userInfo"])
	userID := asString(info["realUserID"])
	if userID == "" {
		return "", "ERROR", "账号信息接口没有返回 realUserID"
	}
	return userID, "", ""
}

func minimaxPanel(data map[string]any) (status int, hasStatus bool, points string, streak int) {
	days, _ := data["days"].([]any)
	if len(days) == 0 {
		return 0, false, "", 0
	}
	var target map[string]any
	for _, raw := range days {
		day := asMap(raw)
		if asBool(day["is_today"]) {
			target = day
			break
		}
	}
	if target == nil {
		target = asMap(days[0])
	}
	points = asString(target["points"])
	if bonus := asString(target["bonus_points"]); bonus != "" {
		points = points + "(+" + bonus + ")"
	}
	st, ok := asInt(target["status"])
	for _, raw := range days {
		if day := asMap(raw); validStatusValue(day["status"]) == 3 {
			streak++
		}
	}
	return st, ok, points, streak
}

func validStatusValue(v any) int {
	n, _ := asInt(v)
	return n
}

func minimaxCredits(points string) *int {
	points = strings.TrimSpace(points)
	if points == "" {
		return nil
	}
	digits := points
	if idx := strings.IndexAny(digits, "(（ "); idx > 0 {
		digits = digits[:idx]
	}
	n, err := strconv.Atoi(strings.TrimSpace(digits))
	if err != nil {
		return nil
	}
	return intPtr(n)
}

func minimaxCall(ctx context.Context, auth minimaxAuth, path string, body map[string]any, userID, platformName string, desktop bool) (int, map[string]any, error) {
	base := strings.TrimRight(os.Getenv("MINIMAX_API_BASE"), "/")
	if base == "" {
		base = "https://agent.minimaxi.com"
	}
	nowMs := time.Now().UnixMilli()
	_, offset := time.Now().Zone()

	pairs := [][2]string{
		{"device_platform", platformName}, {"biz_id", "3"}, {"app_id", "3001"}, {"version_code", "22201"},
	}
	if desktop {
		pairs = append(pairs, [2]string{"is_desktop", "1"}, [2]string{"desktop_version", minimaxAppVersion()})
	}
	pairs = append(pairs,
		[2]string{"unix", strconv.FormatInt(nowMs, 10)},
		[2]string{"timezone_offset", strconv.Itoa(offset)},
		[2]string{"sys_language", "zh"}, [2]string{"lang", "zh"},
		[2]string{"device_id", "0"}, [2]string{"os_name", minimaxOSName()},
		[2]string{"browser_name", "mcode"}, [2]string{"user_id", userID},
		[2]string{"client", "mcode"},
	)
	query := encodeQueryPairs(pairs)

	rawBody := ""
	if body != nil {
		data, _ := json.Marshal(body)
		rawBody = string(data)
	}
	pathQuery := pyQuote(path + "?" + query)
	headers := map[string]string{
		"Accept":        "application/json",
		"Content-Type":  "application/json",
		"User-Agent":    "MiniMaxCode",
		"Authorization": "Bearer " + auth.token,
		"yy":            md5Hex(pathQuery + "_" + rawBody + md5Hex(strconv.FormatInt(nowMs, 10)) + "ooui"),
		"x-timestamp":   strconv.FormatInt(nowMs/1000, 10),
		"x-signature":   md5Hex(strconv.FormatInt(nowMs/1000, 10) + minimaxSignSalt + rawBody),
	}
	method := "GET"
	var payload []byte
	if body != nil {
		method = "POST"
		payload = []byte(rawBody)
	}
	resp, err := doJSONRequest(ctx, method, base+path+"?"+query, headers, payload, minimaxRequestTimeout)
	if err != nil {
		return -1, nil, err
	}
	return resp.Status, resp.Body, nil
}

func minimaxAppVersion() string {
	home, err := os.UserHomeDir()
	if err == nil {
		if data, err := os.ReadFile(filepath.Join(home, ".minimax-code", "current")); err == nil {
			if v := strings.TrimSpace(string(data)); v != "" {
				return v
			}
		}
	}
	return "0.0.0"
}

func minimaxOSName() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

func encodeQueryPairs(pairs [][2]string) string {
	var b strings.Builder
	for i, pair := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(pair[0]))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(pair[1]))
	}
	return b.String()
}

// pyQuote mirrors Python's urllib.parse.quote with the safe set the MiniMax
// client uses, because the signature covers the exact encoded path.
func pyQuote(s string) string {
	const safe = "-_.!~*'()"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte(safe, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%")
		b.WriteString(strings.ToUpper(hex.EncodeToString([]byte{c})))
	}
	return b.String()
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}
