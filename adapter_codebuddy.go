package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	codeBuddyStatusPath = "/v2/billing/meter/checkin-activity-status"
	codeBuddyClaimPath  = "/v2/billing/meter/daily-checkin"
)

type codeBuddyAuth struct {
	token     string
	uid       string
	domain    string
	expiresAt float64
	file      string
}

func runCodeBuddyAdapter(parent context.Context, credentialPath string) AdapterResult {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()

	auth, code, report := loadCodeBuddyAuth(credentialPath)
	diag := map[string]any{"auth_file": credentialPath, "domain": nil, "uid_set": false}
	if code != "" {
		return AdapterResult{Result: code, Report: report, Diag: diag}
	}
	diag["auth_file"] = auth.file
	diag["domain"] = auth.domain
	diag["uid_set"] = auth.uid != ""

	base := strings.TrimRight(os.Getenv("CODEBUDDY_API_BASE"), "/")
	if base == "" {
		base = "https://www.codebuddy.cn"
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + auth.token,
		"X-Domain":      auth.domain,
	}
	if auth.uid != "" {
		headers["X-User-Id"] = auth.uid
	}

	status, body, err := codeBuddyPost(ctx, base+codeBuddyStatusPath, headers)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "网络不可达，签到跳过（" + err.Error() + "）", Diag: diag}
	}
	if codeBuddySessionInvalid(status, body) {
		return AdapterResult{Result: "NO_SESSION", Report: "登录态已失效（" + codeBuddyAPIError(body) + "），请重新登录 CodeBuddy", Diag: diag}
	}
	codeValue, _ := asInt(body["code"])
	if status != 200 || body == nil || codeValue != 0 {
		return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("状态接口异常：%s（HTTP %d）", codeBuddyAPIError(body), status), Diag: diag}
	}

	data := asMap(body["data"])
	diag["streak_days"] = data["streak_days"]
	diag["theme"] = firstNonEmpty(asString(data["theme_name"]), asString(data["activity_name"]))
	creditsValue, hasCredits := asInt(data["total_credits"])
	var credits *int
	if hasCredits {
		credits = intPtr(creditsValue)
	}
	streak, _ := asInt(data["streak_days"])

	suffix := codeBuddySuffix(streak, credits)
	if !asBool(data["active"]) {
		return AdapterResult{Result: "INACTIVE", Report: "CodeBuddy 签到活动未开启" + suffix, Credits: credits, Diag: diag}
	}
	if asBool(data["today_checked_in"]) {
		return AdapterResult{Result: "ALREADY", Report: "今日已签到" + suffix, Credits: credits, Diag: diag}
	}

	ccode, cbody, err := codeBuddyPost(ctx, base+codeBuddyClaimPath, headers)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "领取请求未能送达，下次自动重试", Diag: diag}
	}
	if codeBuddySessionInvalid(ccode, cbody) {
		return AdapterResult{Result: "NO_SESSION", Report: "登录态已失效（" + codeBuddyAPIError(cbody) + "），请重新登录 CodeBuddy", Diag: diag}
	}
	cmsg := codeBuddyAPIError(cbody)
	ccodeValue, _ := asInt(cbody["code"])
	if ccode == 200 && cbody != nil && ccodeValue == 0 {
		cdata := asMap(cbody["data"])
		got, hasGot := asInt(cdata["credit"])
		if s, ok := asInt(cdata["streak_days"]); ok && s > 0 {
			streak = s
		}
		// The claim response omits the new total; re-read it when possible.
		if ncode, nbody, err := codeBuddyPost(ctx, base+codeBuddyStatusPath, headers); err == nil && ncode == 200 {
			if nvalue, _ := asInt(nbody["code"]); nvalue == 0 {
				ndata := asMap(nbody["data"])
				if v, ok := asInt(ndata["total_credits"]); ok {
					creditsValue, hasCredits = v, true
					credits = intPtr(v)
				}
				if s, ok := asInt(ndata["streak_days"]); ok && s > 0 {
					streak = s
				}
			}
		}
		report := "签到成功"
		if hasGot && got > 0 {
			report = fmt.Sprintf("成功领取 %d credits", got)
		}
		out := AdapterResult{Result: "CLAIMED", Report: report + codeBuddySuffix(streak, credits), Credits: credits, Diag: diag}
		if hasGot {
			out.Earned = intPtr(got)
		}
		return out
	}

	lower := strings.ToLower(cmsg)
	if strings.Contains(cmsg, "已签到") || strings.Contains(cmsg, "已领取") || strings.Contains(lower, "already") {
		return AdapterResult{Result: "ALREADY", Report: "今日已签到" + suffix, Credits: credits, Diag: diag}
	}
	return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("领取失败：%s（HTTP %d）", cmsg, ccode), Diag: diag}
}

func loadCodeBuddyAuth(credentialPath string) (codeBuddyAuth, string, string) {
	data, err := os.ReadFile(credentialPath)
	if err != nil {
		return codeBuddyAuth{}, "NO_AUTH", "读取 CodeBuddy 登录态失败，请重新登录 CodeBuddy"
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return codeBuddyAuth{}, "NO_AUTH", "CodeBuddy 登录态文件不是有效 JSON，请重新登录"
	}
	auth := asMap(doc["auth"])
	account := asMap(doc["account"])
	if _, encrypted := auth["accessToken"].(map[string]any); encrypted {
		return codeBuddyAuth{}, "NO_AUTH", "CodeBuddy 桌面端的 token 是加密格式，请用 IDE / 插件登录一次后再导入"
	}
	token := strings.TrimSpace(asString(auth["accessToken"]))
	if token == "" {
		return codeBuddyAuth{}, "NO_AUTH", "登录态里没有 accessToken，请先登录 CodeBuddy"
	}
	expiresAt := asFloat(auth["expiresAt"])
	if expiresAt > 0 && expiresAt/1000 < float64(time.Now().Unix()) {
		return codeBuddyAuth{}, "NO_SESSION", "accessToken 已过期，打开 CodeBuddy IDE / 插件会自动续期"
	}
	domain := strings.TrimSpace(asString(auth["domain"]))
	if domain == "" {
		domain = "www.codebuddy.cn"
	}
	return codeBuddyAuth{
		token:     token,
		uid:       asString(account["uid"]),
		domain:    domain,
		expiresAt: expiresAt,
		file:      credentialPath,
	}, "", ""
}

func codeBuddyPost(ctx context.Context, url string, headers map[string]string) (int, map[string]any, error) {
	resp, err := doJSONRequest(ctx, "POST", url, headers, []byte("{}"), 15*time.Second)
	if err != nil {
		return -1, nil, err
	}
	return resp.Status, resp.Body, nil
}

func codeBuddySessionInvalid(status int, body map[string]any) bool {
	if status == 401 || status == 403 || status == 12153 {
		return true
	}
	if code, ok := asInt(body["code"]); ok {
		return code == 401 || code == 403 || code == 12153
	}
	return false
}

func codeBuddyAPIError(body map[string]any) string {
	if body == nil {
		return ""
	}
	if msg := asString(body["msg"]); msg != "" {
		return msg
	}
	if msg := asString(body["message"]); msg != "" {
		return msg
	}
	if errObj := asMap(body["error"]); errObj != nil {
		if msg := asString(errObj["message"]); msg != "" {
			return msg
		}
	}
	raw, _ := json.Marshal(body)
	return truncate(string(raw), 160)
}

func codeBuddySuffix(streak int, credits *int) string {
	var parts []string
	if streak > 0 {
		parts = append(parts, fmt.Sprintf("连续 %d 天", streak))
	}
	if credits != nil {
		parts = append(parts, fmt.Sprintf("当前 %d credits", *credits))
	}
	if len(parts) == 0 {
		return ""
	}
	return "（" + strings.Join(parts, "，") + "）"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
