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

func modelscopeBaseFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("MODELSCOPE_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return modelscopeBaseURL
}

// runModelscopeAdapter signs in through the user login-info endpoint, which
// is what grants the daily active reward. The reward itself is read from the
// credits ledger: a new daily_active entry after the call means this run
// claimed it, no new entry means it was already granted today.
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

	diag := map[string]any{"base_url": modelscopeBaseFromEnv()}

	before, beforeErr := modelscopeTransactions(ctx, cookieHeader)
	loginInfo, err := modelscopeGet(ctx, modelscopeLoginInfo, cookieHeader)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "无法连接魔搭：" + err.Error(), Diag: diag}
	}
	diag["login_info_status"] = loginInfo.Status
	if ok, reason := modelscopeLoggedIn(loginInfo); !ok {
		return AdapterResult{Result: "NO_SESSION", Report: "魔搭登录态已失效，请重新登录魔搭（" + reason + "）", Diag: diag}
	}

	// The ledger can lag behind the award; short retries avoid reporting
	// "already claimed" for a reward that was just issued.
	var after []modelscopeTx
	afterReady := false
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-ctx.Done():
			}
		}
		list, err := modelscopeTransactions(ctx, cookieHeader)
		if err != nil {
			continue
		}
		after, afterReady = list, true
		if beforeErr != nil || modelscopeHasNewDaily(before, after) {
			break
		}
	}

	var credits *int
	result := "ALREADY"
	report := "魔搭今日已签到，无需重复领取"
	if beforeErr != nil {
		// Without a baseline we cannot prove this run earned anything, so
		// report success without claiming a specific amount.
		result = "OK"
		report = "已调用魔搭签到接口；积分流水暂不可读，未计算本次获得"
	} else if afterReady {
		if modelscopeHasNewDaily(before, after) {
			earned, _ := modelscopeNewEarn(before, after)
			result = "CLAIMED"
			report = fmt.Sprintf("魔搭签到成功，获得 %d 积分", earned)
			if earned <= 0 {
				report = "魔搭签到成功"
			} else {
				credits = intPtr(earned)
			}
		}
	} else {
		result = "OK"
		report = "已调用魔搭签到接口；积分流水读取失败，未计算本次获得"
	}
	diag["transactions_before"] = len(before)
	diag["transactions_after"] = len(after)

	if balance, ok := modelscopeBalance(ctx, cookieHeader); ok {
		diag["balance"] = balance
		return AdapterResult{Result: result, Report: report, Credits: credits, Balance: intPtr(balance), Diag: diag}
	}
	return AdapterResult{Result: result, Report: report, Credits: credits, Diag: diag}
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
	key    string
	rule   string
	kind   string
	amount int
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
			key:    modelscopeTxKey(m),
			rule:   strings.ToLower(firstNonEmptyString(asString(m["rule_key"]), asString(m["ruleKey"]), asString(m["rule"]))),
			kind:   strings.ToUpper(firstNonEmptyString(asString(m["type"]), asString(m["tx_type"]), asString(m["txType"]))),
			amount: firstInt(m, "amount", "credits", "points", "score", "value", "change", "delta"),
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

func modelscopeTxKey(m map[string]any) string {
	for _, key := range []string{"id", "transaction_id", "transactionId", "tx_id", "txId"} {
		if s := asString(m[key]); s != "" {
			return s
		}
	}
	return fmt.Sprintf("%s|%s|%s|%d",
		firstNonEmptyString(asString(m["rule_key"]), asString(m["ruleKey"]), asString(m["rule"])),
		firstNonEmptyString(asString(m["gmt_create"]), asString(m["created_at"]), asString(m["createdAt"]), asString(m["create_time"])),
		firstNonEmptyString(asString(m["type"]), asString(m["tx_type"])),
		firstInt(m, "amount", "credits", "points", "score", "value", "change", "delta"),
	)
}

func modelscopeHasNewDaily(before, after []modelscopeTx) bool {
	seen := map[string]bool{}
	for _, tx := range before {
		seen[tx.key] = true
	}
	for _, tx := range after {
		if tx.rule == "daily_active" && !seen[tx.key] {
			return true
		}
	}
	return false
}

// modelscopeNewEarn sums the rewards issued after the baseline snapshot.
// Only earning entries are counted, so a spend entry cannot hide the award.
func modelscopeNewEarn(before, after []modelscopeTx) (int, bool) {
	seen := map[string]bool{}
	for _, tx := range before {
		seen[tx.key] = true
	}
	total := 0
	found := false
	for _, tx := range after {
		if seen[tx.key] {
			continue
		}
		if tx.kind != "EARN" && tx.rule != "daily_active" && tx.rule != "aliyun_bindlogin" {
			continue
		}
		found = true
		if tx.amount > 0 {
			total += tx.amount
		}
	}
	return total, found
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
		for _, key := range []string{"balance", "total", "totalBalance", "total_balance", "remaining", "amount", "credits", "magicubes"} {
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
