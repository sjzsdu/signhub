package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	qwenworkUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/147.0.0.0 Safari/537.36"
	qwenworkMePath    = "/biz/user/v1/auth/me"
	qwenworkQuotaPath = "/user/v2/quota"
)

func qwenworkAPIBase() string {
	base := strings.TrimRight(os.Getenv("QWENWORK_API_BASE"), "/")
	if base == "" {
		base = "https://qwenwork.cn"
	}
	return base
}

func runQwenworkAdapter(parent context.Context, credentialPath string) AdapterResult {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()

	cookieHeader, cookieNames, err := qwenworkCookieHeader(credentialPath)
	if err != nil {
		return AdapterResult{
			Result: "NO_AUTH",
			Report: err.Error(),
			Diag:   map[string]any{"state_file": credentialPath},
		}
	}
	diag := map[string]any{"state_file": credentialPath, "cookie_count": len(cookieNames)}

	resp, err := qwenworkGet(ctx, qwenworkMePath, cookieHeader)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "网络不可达，千问办公登录跳过（" + err.Error() + "）", Diag: diag}
	}
	if qwenworkUnauthenticated(resp) {
		return AdapterResult{Result: "NO_SESSION", Report: fmt.Sprintf("千问办公登录态已失效（HTTP %d），请重新登录", resp.Status), Diag: diag}
	}
	if resp.Status != 200 || !qwenworkEnvelopeOK(resp.Body) {
		return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("用户信息接口异常：%s（HTTP %d）", qwenworkEnvelopeMsg(resp.Body), resp.Status), Diag: diag}
	}
	me := asMap(resp.Body["data"])
	diag["user_id_set"] = firstNonEmpty(asString(me["id"]), asString(me["userId"]), asString(me["uid"])) != ""

	quotaResp, err := qwenworkGet(ctx, qwenworkQuotaPath, cookieHeader)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "积分接口不可达，下次自动重试", Diag: diag}
	}
	if qwenworkUnauthenticated(quotaResp) {
		return AdapterResult{Result: "NO_SESSION", Report: fmt.Sprintf("千问办公登录态已失效（HTTP %d），请重新登录", quotaResp.Status), Diag: diag}
	}
	if quotaResp.Status != 200 || !qwenworkEnvelopeOK(quotaResp.Body) {
		return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("积分接口异常：%s（HTTP %d）", qwenworkEnvelopeMsg(quotaResp.Body), quotaResp.Status), Diag: diag}
	}

	quota := asMap(quotaResp.Body["data"])
	daily, hasDaily := qwenworkBalance(quota["daily_credits"])
	monthly, hasMonthly := qwenworkBalance(quota["monthly_credits"])
	longterm, hasLongterm := qwenworkBalance(quota["longterm_credits"])
	diag["has_daily_field"] = hasDaily
	if hasDaily {
		diag["daily_credits"] = daily
	}
	if hasMonthly {
		diag["monthly_credits"] = monthly
	}
	if hasLongterm {
		diag["longterm_credits"] = longterm
	}

	if !hasDaily {
		return AdapterResult{
			Result: "INACTIVE",
			Report: fmt.Sprintf("登录态有效；当前账号无每日积分权益（月度 %s / 长期 %s）", formatOptional(monthly, hasMonthly), formatOptional(longterm, hasLongterm)),
			Diag:   diag,
		}
	}
	return AdapterResult{
		Result: "ALREADY",
		Report: fmt.Sprintf("登录成功；今日每日刷新积分 %d（每日 00:00 自动发放，无需手动领取）", daily),
		Diag:   diag,
	}
}

// qwenworkCookieHeader builds the Cookie header from a stored
// Playwright storage_state file.
func qwenworkCookieHeader(credentialPath string) (string, []string, error) {
	data, err := os.ReadFile(credentialPath)
	if err != nil {
		return "", nil, fmt.Errorf("读取千问办公登录态失败，请重新登录")
	}
	var state storageState
	if err := json.Unmarshal(data, &state); err != nil {
		return "", nil, fmt.Errorf("千问办公登录态文件不是有效 JSON，请重新登录")
	}
	var pairs []string
	var names []string
	for _, c := range state.Cookies {
		domain := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		if domain != "qwenwork.cn" && !strings.HasSuffix(domain, ".qwenwork.cn") {
			continue
		}
		if c.Name == "" {
			continue
		}
		pairs = append(pairs, c.Name+"="+c.Value)
		names = append(names, c.Name)
	}
	if len(pairs) == 0 {
		return "", nil, fmt.Errorf("登录态里没有千问办公 Cookie，请重新登录")
	}
	return strings.Join(pairs, "; "), names, nil
}

func qwenworkGet(ctx context.Context, path, cookieHeader string) (httpJSONResponse, error) {
	base := qwenworkAPIBase()
	headers := map[string]string{
		"Cookie":          cookieHeader,
		"Accept":          "application/json, text/plain, */*",
		"Accept-Language": "zh-CN,zh;q=0.9",
		"X-Client-Source": "web",
		"Origin":          base,
		"Referer":         base + "/app/",
		"User-Agent":      qwenworkUserAgent,
	}
	return doJSONRequest(ctx, "GET", base+path, headers, nil, 15*time.Second)
}

func qwenworkEnvelopeOK(body map[string]any) bool {
	if body == nil {
		return false
	}
	code := asString(body["code"])
	return code == "ok" || code == "SUCCESS"
}

func qwenworkEnvelopeMsg(body map[string]any) string {
	if body == nil {
		return ""
	}
	for _, key := range []string{"msg", "message"} {
		if v := asString(body[key]); v != "" {
			return truncate(v, 160)
		}
	}
	raw, _ := json.Marshal(body)
	return truncate(string(raw), 160)
}

func qwenworkUnauthenticated(resp httpJSONResponse) bool {
	if resp.Status == 401 || resp.Status == 403 {
		return true
	}
	if strings.Contains(resp.FinalURL, "/signin") {
		return true
	}
	if resp.Body == nil {
		return true
	}
	switch asString(resp.Body["code"]) {
	case "UNAUTHORIZED", "NOT_LOGIN", "NO_LOGIN", "LOGIN_REQUIRED":
		return true
	}
	return false
}

func qwenworkBalance(v any) (int, bool) {
	m := asMap(v)
	if m == nil {
		return 0, false
	}
	for _, key := range []string{"total_balance", "balance", "total", "amount"} {
		if n, ok := asInt(m[key]); ok {
			return n, true
		}
	}
	return 0, false
}

func formatOptional(v int, ok bool) string {
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%d", v)
}

// qwenworkCheckSession verifies a cookie header by calling the user-info
// endpoint. It is used by the native login flow before saving cookies.
func qwenworkCheckSession(ctx context.Context, cookieHeader string) error {
	resp, err := qwenworkGet(ctx, qwenworkMePath, cookieHeader)
	if err != nil {
		return err
	}
	if qwenworkUnauthenticated(resp) {
		return fmt.Errorf("登录状态尚未生效")
	}
	if resp.Status != 200 || !qwenworkEnvelopeOK(resp.Body) {
		return fmt.Errorf("用户信息接口异常：%s", qwenworkEnvelopeMsg(resp.Body))
	}
	return nil
}

// cookieHeaderFromSession joins mygo cookies for a manual HTTP request.
func cookieHeaderFromSession(cookies []mygo.Cookie) string {
	pairs := make([]string, 0, len(cookies))
	for _, c := range cookies {
		if c.Name == "" {
			continue
		}
		pairs = append(pairs, c.Name+"="+c.Value)
	}
	return strings.Join(pairs, "; ")
}
