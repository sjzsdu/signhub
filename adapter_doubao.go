package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	doubaoCheckinURL  = "https://www.doubao.com/pc/agent-explore"
	doubaoDefaultVer  = "2.34.12"
	doubaoChromium    = "147"
	doubaoSettleDelay = 6 * time.Second
	doubaoTimeout     = 3 * time.Minute
)

func doubaoCheckinURLFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("DOUBAO_CHECKIN_URL")); v != "" {
		return v
	}
	return doubaoCheckinURL
}

func doubaoAppVersion() string {
	if v := strings.TrimSpace(os.Getenv("DOUBAO_APP_VERSION")); v != "" {
		return v
	}
	return doubaoDefaultVer
}

func doubaoSamanthaUA() string {
	chrome := strings.TrimSpace(os.Getenv("DOUBAO_CHROME_VERSION"))
	if chrome == "" {
		chrome = doubaoChromium
	}
	return fmt.Sprintf("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%s.0.0.0 Safari/537.36 SamanthaDoubao/%s", chrome, doubaoAppVersion())
}

func runDoubaoAdapter(parent context.Context, acc Account, credentialPath string) AdapterResult {
	ctx, cancel := context.WithTimeout(parent, doubaoTimeout)
	defer cancel()

	data, err := os.ReadFile(credentialPath)
	if err != nil {
		return AdapterResult{Result: "NO_AUTH", Report: "读取豆包登录态失败，请重新登录豆包"}
	}
	var state storageState
	if err := json.Unmarshal(data, &state); err != nil || len(state.Cookies) == 0 {
		return AdapterResult{Result: "NO_AUTH", Report: "豆包登录态文件无效，请重新登录豆包"}
	}

	sess := mygo.NewSession("account-" + acc.ID)
	_ = sess.Cookies.Clear()
	for _, c := range state.Cookies {
		ck := stateCookieToMygo(c)
		if err := sess.Cookies.Set(ck); err != nil {
			// SameSite=None without Secure is rejected; Lax still sends the
			// cookie on top-level navigation, which is all we need here.
			ck.SameSite = ""
			_ = sess.Cookies.Set(ck)
		}
	}

	diag := map[string]any{
		"app_version": doubaoAppVersion(),
		"ua_samantha": doubaoSamanthaUA(),
		"headless":    true,
	}
	win, err := newHiddenWindow(mygo.WindowOptions{
		Title:  "SignHub - 豆包签到",
		URL:    doubaoCheckinURLFromEnv(),
		Width:  1280,
		Height: 900,
		Hidden: true,
		Page: mygo.PageOptions{
			Session:              sess,
			UserAgent:            doubaoSamanthaUA(),
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	if err != nil {
		return AdapterResult{Result: "ERROR", Report: "无法打开豆包签到页面：" + err.Error(), Diag: diag}
	}
	defer func() {
		win.Close()
		_ = sess.Cookies.Clear()
	}()

	page := win.Page()
	waitDoubaoPage(ctx, page, 60*time.Second)
	select {
	case <-time.After(doubaoSettleDelay):
	case <-ctx.Done():
		return AdapterResult{Result: "ERROR", Report: "豆包签到超时", Diag: diag}
	}

	cookies, _ := sess.Cookies.List(mygo.CookieFilter{Domain: "doubao.com"})
	pageURL := page.URL()
	diag["url"] = pageURL
	if strings.Contains(pageURL, "loginSuccessBackUrl") || len(cookies) == 0 {
		return AdapterResult{Result: "NO_SESSION", Report: "豆包登录态已失效，请重新登录豆包", Diag: diag}
	}

	var result map[string]any
	var evalErr error
	for attempt := 0; attempt < 3; attempt++ {
		raw, err := page.EvalContext(ctx, doubaoCheckinScript)
		if err != nil {
			evalErr = err
		} else {
			evalErr = nil
			result, _ = raw.(map[string]any)
			// The sign-in module is rendered by an async campaign request;
			// give it more time when the card has not appeared yet.
			if asString(result["state"]) != "missing" {
				break
			}
		}
		if attempt < 2 {
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
			}
		}
	}
	if evalErr != nil {
		return AdapterResult{Result: "ERROR", Report: "读取豆包签到页失败：" + evalErr.Error(), Diag: diag}
	}
	bodyText := asString(result["body"])
	diag["page_hint"] = truncate(regexp.MustCompile(`\s+`).ReplaceAllString(bodyText, " "), 160)

	if strings.Contains(bodyText, "该活动仅支持在豆包电脑版参与") || strings.Contains(bodyText, "版本过低") {
		return AdapterResult{
			Result: "ERROR",
			Report: fmt.Sprintf("签到页要求电脑版客户端（UA 版本需不低于 %s），可设置 DOUBAO_APP_VERSION 后重试", doubaoAppVersion()),
			Diag:   diag,
		}
	}

	stateName := asString(result["state"])
	switch stateName {
	case "already":
		_ = saveDoubaoState(credentialPath, sess)
		return AdapterResult{Result: "ALREADY", Report: "豆包今日已签到，无需重复领取", Diag: diag}
	case "claimed":
		_ = saveDoubaoState(credentialPath, sess)
		amount := doubaoAmount(bodyText)
		report := "签到成功"
		var credits *int
		if amount > 0 {
			credits = intPtr(amount)
			report = fmt.Sprintf("成功领取 %d 额度", amount)
		}
		return AdapterResult{Result: "CLAIMED", Report: report, Credits: credits, Diag: diag}
	case "missing":
		if strings.Contains(bodyText, "活动已结束") || strings.Contains(bodyText, "暂未开放") {
			return AdapterResult{Result: "INACTIVE", Report: "豆包当前没有可参与的签到活动", Diag: diag}
		}
		return AdapterResult{Result: "ERROR", Report: "页面未出现签到模块（活动可能未开放/改版）", Diag: diag}
	case "nobutton":
		return AdapterResult{Result: "ERROR", Report: "签到按钮不可点击（可能被弹窗遮挡）", Diag: diag}
	case "nocard":
		return AdapterResult{Result: "ERROR", Report: "没找到「立即签到」按钮，页面结构可能已改版", Diag: diag}
	default:
		return AdapterResult{Result: "ERROR", Report: "点击后未检测到签到成功反馈", Diag: diag}
	}
}

const doubaoCheckinScript = `const wait = ms => new Promise(r => setTimeout(r, ms));
const deepAll = (selector) => {
  const found = [];
  const visit = (root) => {
    try { found.push(...root.querySelectorAll(selector)); } catch (e) {}
    let nodes = [];
    try { nodes = root.querySelectorAll('*'); } catch (e) {}
    for (const el of nodes) { if (el.shadowRoot) visit(el.shadowRoot); }
  };
  visit(document);
  return found;
};
const bodyOf = () => document.body ? document.body.innerText : '';
const cardOf = () => {
  const list = deepAll('[data-reward-code="daily_signin"]');
  return list.length ? (list[0].innerText || list[0].textContent || '') : null;
};
const snap = () => ({url: location.href, body: bodyOf().slice(0, 4000), card: cardOf()});
let info = snap();
if (!info.card && !info.body.includes('立即签到') && !info.body.includes('每日签到') && !info.body.includes('已签到')) {
  return Object.assign(info, {state: 'missing'});
}
const scope = info.card || info.body;
const pending = scope.includes('立即签到');
if (!pending && (scope.includes('已签到') || info.body.includes('已签到'))) {
  return Object.assign(info, {state: 'already'});
}
if (!pending) {
  return Object.assign(info, {state: 'nocard'});
}
const visible = (el) => {
  const rect = el.getBoundingClientRect();
  const style = getComputedStyle(el);
  return rect.width > 0 && rect.height > 0 && style.visibility !== 'hidden' && style.display !== 'none';
};
const buttons = deepAll('button').filter(b => ((b.innerText || b.textContent || '').includes('立即签到')) && visible(b));
if (!buttons.length) {
  return Object.assign(info, {state: 'nobutton'});
}
buttons[0].click();
await wait(6000);
const after = snap();
const scope2 = after.card || after.body;
if (after.body.includes('签到成功') || after.body.includes('领取成功') || scope2.includes('已签到') || after.body.includes('已签到')) {
  return Object.assign(after, {state: 'claimed'});
}
return Object.assign(after, {state: 'no_feedback'});`

const doubaoAmountPattern = `(?:累计获得额度[：:]\s*(\d+)|领取\s*(\d+)\s*额度|(\d+)\s*额度)`

var doubaoAmountRe = regexp.MustCompile(doubaoAmountPattern)

func doubaoAmount(text string) int {
	m := doubaoAmountRe.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	for i := 1; i < len(m); i++ {
		if m[i] == "" {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(m[i], "%d", &n); err == nil {
			return n
		}
	}
	return 0
}

func stateCookieToMygo(c stateCookie) mygo.Cookie {
	ck := mygo.Cookie{
		Name:     c.Name,
		Value:    c.Value,
		Domain:   c.Domain,
		Path:     c.Path,
		Secure:   c.Secure,
		HTTPOnly: c.HTTPOnly,
	}
	if ck.Path == "" {
		ck.Path = "/"
	}
	if c.Expires > 0 {
		ck.Expires = time.Unix(int64(c.Expires), 0)
	}
	switch strings.ToLower(c.SameSite) {
	case "strict":
		ck.SameSite = mygo.CookieSameSiteStrict
	case "none":
		ck.SameSite = mygo.CookieSameSiteNone
	case "lax":
		ck.SameSite = mygo.CookieSameSiteLax
	}
	return ck
}

func saveDoubaoState(credentialPath string, sess *mygo.Session) error {
	cookies, err := sess.Cookies.List(mygo.CookieFilter{Domain: "doubao.com"})
	if err != nil || len(cookies) == 0 {
		return err
	}
	state := storageState{Cookies: make([]stateCookie, 0, len(cookies)), Origins: []any{}}
	for _, c := range cookies {
		state.Cookies = append(state.Cookies, stateCookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   c.Domain,
			Path:     c.Path,
			Expires:  expiresUnix(c.Expires),
			HTTPOnly: c.HTTPOnly,
			Secure:   c.Secure,
			SameSite: sameSiteName(c.SameSite),
		})
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFile0600(credentialPath, data)
}

func waitDoubaoPage(ctx context.Context, page *mygo.Page, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if v, err := page.EvalContext(ctx, "location.href + '|' + document.readyState"); err == nil {
			state := asString(v)
			if strings.Contains(state, "|complete") && !strings.HasPrefix(state, "about:") {
				return
			}
		}
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
}

func newHiddenWindow(opts mygo.WindowOptions) (win *mygo.Window, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return mygo.NewWindow(opts), nil
}
