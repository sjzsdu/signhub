package main

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	webCheckinTimeout     = 3 * time.Minute
	webCheckinSettleDelay = 8 * time.Second
	webCheckinPollTimeout = 30 * time.Second
	webCheckinPollEvery   = 3 * time.Second
)

// webCheckinSpec parameterizes the hidden-WebView sign-in used by platforms
// that only expose their daily reward through a web page.
type webCheckinSpec struct {
	Platform string
	// URL is the page opened for the check-in.
	URL string
	// URLEnv lets the user point the adapter at a different page without a
	// new build, e.g. after the platform rearranges its site.
	URLEnv string
	Title  string
	// Domain filters the login cookies this platform uses.
	Domain string
}

func (s webCheckinSpec) checkinURL() string {
	if v := strings.TrimSpace(os.Getenv(s.URLEnv)); v != "" {
		return v
	}
	return s.URL
}

func runWebCheckinAdapter(parent context.Context, acc Account, credentialPath string, spec webCheckinSpec) AdapterResult {
	ctx, cancel := context.WithTimeout(parent, webCheckinTimeout)
	defer cancel()

	data, err := os.ReadFile(credentialPath)
	if err != nil {
		return AdapterResult{Result: "NO_AUTH", Report: "读取" + spec.Platform + "登录态失败，请重新登录"}
	}
	var state storageState
	if err := json.Unmarshal(data, &state); err != nil || len(state.Cookies) == 0 {
		return AdapterResult{Result: "NO_AUTH", Report: spec.Platform + "登录态文件无效，请重新登录"}
	}

	sess := mygo.NewSession("account-" + acc.ID)
	_ = sess.Cookies.Clear()
	for _, c := range state.Cookies {
		ck := stateCookieToMygo(c)
		if err := sess.Cookies.Set(ck); err != nil {
			// SameSite=None without Secure is rejected; Lax still sends the
			// cookie on top-level navigation.
			ck.SameSite = ""
			_ = sess.Cookies.Set(ck)
		}
	}

	diag := map[string]any{"platform": spec.Platform, "headless": true}
	win, err := newHiddenWindow(mygo.WindowOptions{
		Title:  spec.Title,
		URL:    spec.checkinURL(),
		Width:  1280,
		Height: 900,
		Hidden: true,
		Page: mygo.PageOptions{
			Session:              sess,
			UserAgent:            browserUA,
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	if err != nil {
		return AdapterResult{Result: "ERROR", Report: "无法打开" + spec.Platform + "签到页面：" + err.Error(), Diag: diag}
	}
	defer func() {
		win.Close()
		_ = sess.Cookies.Clear()
	}()

	page := win.Page()
	waitPageLoaded(ctx, page, 60*time.Second)
	select {
	case <-time.After(webCheckinSettleDelay):
	case <-ctx.Done():
		return AdapterResult{Result: "ERROR", Report: spec.Platform + "签到超时", Diag: diag}
	}

	cookies, _ := sess.Cookies.List(mygo.CookieFilter{Domain: spec.Domain})
	pageURL := page.URL()
	diag["url"] = pageURL
	if len(cookies) == 0 {
		return AdapterResult{Result: "NO_SESSION", Report: spec.Platform + "登录态已失效，请重新登录", Diag: diag}
	}

	var result map[string]any
	pollDeadline := time.Now().Add(webCheckinPollTimeout)
	for {
		raw, err := page.EvalContext(ctx, webCheckinScript)
		if err == nil {
			result, _ = raw.(map[string]any)
			state := asString(result["state"])
			// "auto" is also the final answer when the platform grants the
			// reward on login, so only keep polling while the page still
			// looks like an empty skeleton.
			if state != "auto" || len(strings.TrimSpace(asString(result["body"]))) >= 60 {
				break
			}
		}
		if time.Now().After(pollDeadline) {
			break
		}
		select {
		case <-time.After(webCheckinPollEvery):
		case <-ctx.Done():
		}
	}
	if result == nil {
		return AdapterResult{Result: "ERROR", Report: "读取" + spec.Platform + "签到页失败", Diag: diag}
	}

	bodyText := asString(result["body"])
	diag["page_hint"] = truncate(regexp.MustCompile(`\s+`).ReplaceAllString(bodyText, " "), 160)

	switch asString(result["state"]) {
	case "login":
		return AdapterResult{Result: "NO_SESSION", Report: spec.Platform + "登录态已失效，请重新登录", Diag: diag}
	case "already":
		return AdapterResult{Result: "ALREADY", Report: spec.Platform + "今日已签到，无需重复领取", Diag: diag}
	case "claimed":
		return AdapterResult{Result: "CLAIMED", Report: spec.Platform + "签到成功", Diag: diag}
	case "auto":
		return AdapterResult{
			Result: "OK",
			Report: spec.Platform + "登录态有效；页面未提供手动签到入口，按登录自动发放处理",
			Diag:   diag,
		}
	case "no_feedback":
		return AdapterResult{Result: "ERROR", Report: "点击签到后未检测到成功反馈，页面结构可能已改版", Diag: diag}
	default:
		return AdapterResult{Result: "ERROR", Report: "未识别" + spec.Platform + "签到页状态", Diag: diag}
	}
}

// webCheckinScript looks for a daily check-in / reward-claim control by its
// visible text rather than a hard-coded selector, so a CSS reshuffle does not
// break the adapter.
const webCheckinScript = `const wait = ms => new Promise(r => setTimeout(r, ms));
const visible = el => {
  const rect = el.getBoundingClientRect();
  const style = getComputedStyle(el);
  return rect.width > 0 && rect.height > 0 && style.visibility !== 'hidden' && style.display !== 'none';
};
const bodyOf = () => document.body ? document.body.innerText : '';
const snap = () => ({url: location.href, body: bodyOf().slice(0, 4000)});
const labels = new Set(['签到', '立即签到', '去签到', '打卡', '立即打卡', '领取', '立即领取', '去领取']);
const navLabels = new Set(['任务中心', '每日任务', '签到中心', '福利中心']);
const isLogin = s => /扫码登录|验证码登录|手机号登录|请先登录/.test(s.body) ||
  /login|signin|logon|passport/.test(s.url.toLowerCase());
const isDone = text => /签到成功|领取成功|已签到|已领取|今日已签到/.test(text);
const pick = labelsOf => Array.from(document.querySelectorAll('button, a, div, span')).filter(el => {
  if (!visible(el)) return false;
  const text = (el.innerText || el.textContent || '').trim();
  return labelsOf.has(text);
});
const loginLabels = new Set(['登录', '立即登录', '去登录']);
let s = snap();
if (isLogin(s) || pick(loginLabels).length) return Object.assign(s, {state: 'login'});
if (isDone(s.body)) return Object.assign(s, {state: 'already'});
let buttons = pick(labels);
if (!buttons.length) {
  const navs = pick(navLabels);
  if (navs.length) {
    navs[0].click();
    await wait(4500);
    s = snap();
    if (isDone(s.body)) return Object.assign(s, {state: 'already'});
    buttons = pick(labels);
  }
}
if (!buttons.length) return Object.assign(s, {state: 'auto'});
buttons[0].click();
await wait(5000);
const after = snap();
if (isDone(after.body)) return Object.assign(after, {state: 'claimed'});
return Object.assign(after, {state: 'no_feedback'});`
