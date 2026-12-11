package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	modelscopeBaseURL     = "https://modelscope.cn"
	modelscopeLoginInfo   = "/api/v1/users/login/info"
	modelscopeBalancePath = "/openapi/v1/magicubes/balance"
	modelscopeTxPath      = "/openapi/v1/magicubes/transactions?page=1&page_size=50"
	modelscopeTimeout     = 30 * time.Second
	browserUA             = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// modelscopeDailyRules are the ledger rule keys of the daily sign-in grant.
// Rows are aggregated per (day, rule_key): a second grant the same day grows
// the row's total_amount instead of adding a new row, so we compare the
// day's summed amount, not row identity.
var modelscopeDailyRules = map[string]bool{
	"daily_active":     true,
	"aliyun_bindlogin": true,
}

func modelscopeBaseFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("MODELSCOPE_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return modelscopeBaseURL
}

// beijingDay is today's date in Beijing (UTC+8), the timezone ModelScope
// stamps the credit ledger in.
func beijingDay() string {
	return time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
}

// runModelscopeAdapter signs in through the user login-info endpoint.
// ModelScope has no check-in API: a website sign-in (which login/info counts
// as) auto-grants the daily reward, once per Beijing day. We read the credit
// ledger before and after the touch; a growth in today's daily-rule amount
// means this run claimed it.
func runModelscopeAdapter(parent context.Context, credentialPath string) AdapterResult {
	ctx, cancel := context.WithTimeout(parent, 2*modelscopeTimeout)
	defer cancel()

	data, err := os.ReadFile(credentialPath)
	if err != nil {
		return AdapterResult{Result: "NO_AUTH", Report: "读取魔搭登录态失败，请重新登录魔搭"}
	}
	var state storageState
	if err := json.Unmarshal(data, &state); err != nil || len(state.Cookies) == 0 {
		return AdapterResult{Result: "NO_AUTH", Report: "魔搭登录态文件无效，请重新登录魔搭"}
	}
	cookieHeader := storageStateCookieHeader(state, "modelscope.cn", "m_session_id")
	if cookieHeader == "" {
		return AdapterResult{Result: "NO_SESSION", Report: "魔搭登录态里没有 m_session_id，请重新登录魔搭"}
	}

	today := beijingDay()
	diag := map[string]any{"base_url": modelscopeBaseFromEnv(), "today": today}

	before, beforeErr := modelscopeTransactions(ctx, cookieHeader)
	beforeSum := 0
	if beforeErr == nil {
		beforeSum = modelscopeTodayGrant(before, today)
	}
	diag["before_grant"] = beforeSum
	diag["transactions_before"] = len(before)

	// Already granted today: do not touch again, so we don't record an extra
	// sign-in for nothing.
	if beforeErr == nil && beforeSum > 0 {
		return modelscopeWithBalance(ctx, cookieHeader, AdapterResult{
			Result: "ALREADY", Report: "魔搭今日已签到，无需重复领取", Diag: diag,
		})
	}

	loginInfo, err := modelscopeGet(ctx, modelscopeLoginInfo, cookieHeader)
	if err != nil {
		return modelscopeWithBalance(ctx, cookieHeader, AdapterResult{
			Result: "NETWORK", Report: "无法连接魔搭：" + err.Error(), Diag: diag,
		})
	}
	diag["login_info_status"] = loginInfo.Status
	if ok, reason := modelscopeLoggedIn(loginInfo); !ok {
		return AdapterResult{Result: "NO_SESSION", Report: "魔搭登录态已失效，请重新登录魔搭（" + reason + "）", Diag: diag}
	}

	// The ledger can lag behind the award; poll until today's daily-rule
	// amount grows or the retries run out.
	afterSum := beforeSum
	afterReady := beforeErr == nil
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-ctx.Done():
			}
		}
		rows, err := modelscopeTransactions(ctx, cookieHeader)
		if err != nil {
			continue
		}
		afterReady = true
		if s := modelscopeTodayGrant(rows, today); s > afterSum {
			afterSum = s
			break
		}
	}
	diag["after_grant"] = afterSum

	var result, report string
	var credits *int
	gain := afterSum - beforeSum
	switch {
	case gain > 0:
		result = "CLAIMED"
		report = fmt.Sprintf("魔搭签到成功，获得 %d 积分", gain)
		credits = intPtr(gain)
	case beforeErr != nil:
		result = "OK"
		report = "已登录魔搭；积分流水暂不可读，未计算本次获得"
	case !afterReady:
		result = "OK"
		report = "已登录魔搭；积分流水读取失败，无法确认是否发放"
	default:
		// The sign-in went through but the platform granted nothing today.
		result = "OK"
		report = "已登录魔搭，今日暂未发放积分（平台按每日登录自动发放，部分账号/时段可能延迟或不发放）"
	}
	return modelscopeWithBalance(ctx, cookieHeader, AdapterResult{
		Result: result, Report: report, Credits: credits, Diag: diag,
	})
}

func modelscopeWithBalance(ctx context.Context, cookieHeader string, res AdapterResult) AdapterResult {
	if balance, ok := modelscopeBalance(ctx, cookieHeader); ok {
		res.Diag["balance"] = balance
		res.Balance = intPtr(balance)
	}
	return res
}

func modelscopeGet(ctx context.Context, path, cookieHeader string) (httpJSONResponse, error) {
	base := modelscopeBaseFromEnv()
	return doJSONRequest(ctx, http.MethodGet, base+path, map[string]string{
		"Cookie":     cookieHeader,
		"Accept":     "application/json",
		"User-Agent": browserUA,
		"Referer":    base + "/",
	}, nil, modelscopeTimeout)
}

// storageStateCookieHeader builds a Cookie header from the saved login state.
// required names a cookie that must be present for the platform to be
// considered connected.
func storageStateCookieHeader(state storageState, domain, required string) string {
	seen := map[string]bool{}
	var parts []string
	for _, c := range state.Cookies {
		name := strings.TrimSpace(c.Name)
		if name == "" || seen[name] || !strings.Contains(strings.ToLower(c.Domain), domain) {
			continue
		}
		seen[name] = true
		parts = append(parts, name+"="+c.Value)
	}
	if required != "" && !seen[required] {
		return ""
	}
	return strings.Join(parts, "; ")
}

func modelscopeLoggedIn(res httpJSONResponse) (bool, string) {
	if res.Status == http.StatusUnauthorized || res.Status == http.StatusForbidden {
		return false, "未登录"
	}
	if res.Body == nil {
		return false, "登录信息接口返回了非 JSON 内容"
	}
	msg := firstNonEmptyString(asString(res.Body["message"]), asString(res.Body["Message"]), asString(res.Body["msg"]), "未登录")
	// Different ModelScope services use snake_case or PascalCase envelopes.
	code, hasCode := res.Body["code"]
	if !hasCode {
		code, hasCode = res.Body["Code"]
	}
	if hasCode {
		switch v := code.(type) {
		case string:
			if v != "" && v != "0" && v != "200" && !strings.EqualFold(v, "success") {
				return false, msg
			}
		default:
			if n, ok := asInt(v); ok && n != 0 && n != 200 {
				return false, msg
			}
		}
	}
	success, hasSuccess := res.Body["success"]
	if !hasSuccess {
		success, hasSuccess = res.Body["Success"]
	}
	if hasSuccess && !asBool(success) {
		return false, msg
	}
	if len(modelscopeData(res.Body)) == 0 && strings.Contains(msg, "登录") {
		return false, "登录信息为空"
	}
	return true, ""
}

// modelscopeData accepts both lower- and upper-case response envelopes used
// by different ModelScope deployments.
func modelscopeData(body map[string]any) map[string]any {
	for _, key := range []string{"data", "Data"} {
		if m := asMap(body[key]); len(m) > 0 {
			return m
		}
	}
	return nil
}

type modelscopeTx struct {
	date   string // gmt_created value, e.g. "2026-09-15"
	rule   string // rule_key, lower-cased
	amount int    // total_amount
}

func modelscopeTransactions(ctx context.Context, cookieHeader string) ([]modelscopeTx, error) {
	res, err := modelscopeGet(ctx, modelscopeTxPath, cookieHeader)
	if err != nil {
		return nil, err
	}
	if res.Body == nil {
		return nil, fmt.Errorf("积分流水接口返回了非 JSON 内容（HTTP %d）", res.Status)
	}
	data := modelscopeData(res.Body)
	if len(data) == 0 {
		data = res.Body
	}
	items := modelscopeList(data)
	if items == nil {
		return nil, fmt.Errorf("积分流水接口没有返回列表（HTTP %d）", res.Status)
	}
	out := make([]modelscopeTx, 0, len(items))
	for _, item := range items {
		m := asMap(item)
		if len(m) == 0 {
			continue
		}
		out = append(out, modelscopeTx{
			date:   strings.TrimSpace(firstNonEmptyString(asString(m["gmt_created"]), asString(m["gmt_create"]), asString(m["created_at"]), asString(m["createdAt"]))),
			rule:   strings.ToLower(firstNonEmptyString(asString(m["rule_key"]), asString(m["ruleKey"]), asString(m["rule"]))),
			amount: firstInt(m, "total_amount", "amount", "credits", "points", "score", "value", "change", "delta"),
		})
	}
	return out, nil
}

func modelscopeList(data map[string]any) []any {
	for _, key := range []string{"list", "records", "items", "transactions", "rows"} {
		if arr, ok := data[key].([]any); ok {
			return arr
		}
	}
	return nil
}

// modelscopeTodayGrant sums total_amount of today's daily-grant rows.
func modelscopeTodayGrant(rows []modelscopeTx, today string) int {
	total := 0
	for _, r := range rows {
		if r.rule == "" || !modelscopeDailyRules[r.rule] {
			continue
		}
		if !strings.HasPrefix(r.date, today) {
			continue
		}
		if r.amount > 0 {
			total += r.amount
		}
	}
	return total
}

func modelscopeBalance(ctx context.Context, cookieHeader string) (int, bool) {
	res, err := modelscopeGet(ctx, modelscopeBalancePath, cookieHeader)
	if err != nil || res.Body == nil {
		return 0, false
	}
	return modelscopeBalanceValue(res.Body)
}

func modelscopeBalanceValue(body map[string]any) (int, bool) {
	raw, ok := body["data"]
	if !ok {
		raw = body["Data"]
	}
	switch v := raw.(type) {
	case float64:
		return int(v), true
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i), true
		}
	case map[string]any:
		for _, key := range []string{"available_balance", "total_balance", "balance", "total", "totalBalance", "remaining", "amount", "credits", "magicubes"} {
			if n, ok := asInt(v[key]); ok {
				return n, true
			}
		}
	}
	return 0, false
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func firstInt(m map[string]any, keys ...string) int {
	for _, key := range keys {
		if n, ok := asInt(m[key]); ok {
			return n
		}
		if f := asFloat(m[key]); f != 0 {
			return int(f)
		}
	}
	return 0
}
