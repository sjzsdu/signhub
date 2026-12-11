package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const loginCaptureTimeout = 5 * time.Minute

// cookieLoginSpec describes how one platform's login window is captured.
type cookieLoginSpec struct {
	// URL is the page opened for login.
	URL string
	// Domain filters the cookies kept from the login session.
	Domain string
	// Title is the window title; %s is the account alias.
	Title string
	// Note is announced after a successful capture.
	Note string
	// Markers are cookie names that prove the login completed.
	Markers []string
	// MinCookies allows capture without a known marker, for platforms whose
	// cookie names are not stable.
	MinCookies int
	// RequireLoggedInURL skips capture while the page still looks like a
	// login page, which guards platforms that set anonymous cookies before
	// the user signs in.
	RequireLoggedInURL bool
}

// stateCookie is one cookie of a Playwright storage_state file. The Doubao
// login flow saves this format.
type stateCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite"`
}

type storageState struct {
	Cookies []stateCookie `json:"cookies"`
	Origins []any         `json:"origins"`
}

// connect opens whatever the platform needs to obtain a credential, then
// stores it in the account directory. Long-running work happens on a
// goroutine; the returned message is shown to the user immediately.
func (a *AccountService) connect(acc Account) (string, error) {
	switch acc.Platform {
	case PlatformDoubao:
		a.connectDoubao(acc)
		return "已打开豆包登录窗口，请在窗口中扫码登录，登录成功后会自动捕获登录态", nil
	case PlatformTrae:
		return a.startTraeLogin(acc)
	case PlatformMinimax:
		msg, err := a.importLocalMinimax(acc)
		if err == nil {
			return msg, nil
		}
		return a.startMcodeLogin(acc)
	case PlatformCodeBuddy:
		if err := a.importLocalCodeBuddy(acc); err != nil {
			return "", err
		}
		return "已导入本机 CodeBuddy 登录态", nil
	case PlatformModelscope:
		a.connectCookieLogin(acc, cookieLoginSpec{
			URL:     "https://modelscope.cn/login",
			Domain:  "modelscope.cn",
			Title:   "SignHub - 登录魔搭（%s）",
			Note:    "魔搭登录态已捕获",
			Markers: []string{"m_session_id"},
		})
		return "已打开魔搭登录窗口，请登录，登录成功后会自动捕获登录态", nil
	case PlatformJimeng:
		a.connectCookieLogin(acc, cookieLoginSpec{
			URL:     "https://jimeng.jianying.com/ai-tool/home",
			Domain:  "jianying.com",
			Title:   "SignHub - 登录即梦（%s）",
			Note:    "即梦登录态已捕获",
			Markers: []string{"sessionid", "sessionid_ss"},
		})
		return "已打开即梦登录窗口，请登录，登录成功后会自动捕获登录态", nil
	case PlatformKling:
		a.connectCookieLogin(acc, cookieLoginSpec{
			URL:                klingLoginURL(),
			Domain:             "klingai.com",
			Title:              "SignHub - 登录可灵（%s）",
			Note:               "可灵登录态已捕获",
			Markers:            []string{"klingai_token", "kling_token", "userId", "user_id"},
			MinCookies:         4,
			RequireLoggedInURL: true,
		})
		return "已打开可灵登录窗口，请登录，登录成功后会自动捕获登录态", nil
	}
	return "", fmt.Errorf("不支持的平台：%s", acc.Platform)
}

// connectFresh backs the renew action. Renewals must not silently reuse the
// same local login state that just failed.
func (a *AccountService) connectFresh(acc Account) (string, error) {
	if acc.Platform == PlatformMinimax {
		return a.startMcodeLogin(acc)
	}
	return a.connect(acc)
}

// connectDoubao opens the doubao page in an isolated per-account session
// and polls that session's cookies until sessionid appears.
func (a *AccountService) connectDoubao(acc Account) {
	a.connectCookieLogin(acc, cookieLoginSpec{
		URL:     "https://www.doubao.com/chat/",
		Domain:  "doubao.com",
		Title:   "SignHub - 登录豆包（%s）",
		Note:    "豆包登录态已捕获",
		Markers: []string{"sessionid", "sessionid_ss"},
	})
}

// connectCookieLogin opens spec.URL in an isolated per-account session and
// polls its cookies, saving a Playwright storage_state once the login looks
// complete.
func (a *AccountService) connectCookieLogin(acc Account, spec cookieLoginSpec) {
	sess := mygo.NewSession("account-" + acc.ID)
	// A fresh login window must not inherit cookies of an older attempt.
	_ = sess.Cookies.Clear()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:  fmt.Sprintf(spec.Title, acc.Name),
		URL:    spec.URL,
		Width:  1000,
		Height: 760,
		Page:   mygo.PageOptions{Session: sess},
	})
	win.Focus()

	var once sync.Once
	finished := make(chan struct{})
	finish := func(err error) {
		once.Do(func() {
			close(finished)
			if err != nil {
				a.updateConnectResult(acc.ID, "", err)
			}
			win.Close()
		})
	}

	win.OnClosed(func() {
		select {
		case <-finished:
		default:
			finish(errors.New("登录窗口已关闭，未捕获到登录态"))
		}
	})

	go func() {
		deadline := time.NewTimer(loginCaptureTimeout)
		defer deadline.Stop()
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-finished:
				return
			case <-deadline.C:
				finish(errors.New("等待登录超时，请重试"))
				return
			case <-ticker.C:
				cookies, err := sess.Cookies.List(mygo.CookieFilter{Domain: spec.Domain})
				if err != nil || !cookieLoginReady(spec, cookies, loginWindowURL(win)) {
					continue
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
				if err == nil {
					err = writeFile0600(a.Store.CredentialPath(acc), data)
				}
				if err != nil {
					finish(err)
					return
				}
				// The cookies are saved; leave no live session behind so the
				// next login window starts clean.
				_ = sess.Cookies.Clear()
				finish(nil)
				a.updateConnectResult(acc.ID, spec.Note, nil)
				return
			}
		}
	}()
}

// cookieLoginReady decides whether the captured cookies mean the user has
// actually signed in, not merely that the landing page has loaded.
func cookieLoginReady(spec cookieLoginSpec, cookies []mygo.Cookie, pageURL string) bool {
	if len(cookies) == 0 {
		return false
	}
	if spec.RequireLoggedInURL && (pageURL == "" || looksLikeLoginURL(pageURL)) {
		return false
	}
	if spec.MinCookies > 0 && len(cookies) >= spec.MinCookies {
		return true
	}
	for _, c := range cookies {
		for _, marker := range spec.Markers {
			if c.Name == marker {
				return true
			}
		}
	}
	return false
}

func looksLikeLoginURL(u string) bool {
	l := strings.ToLower(u)
	for _, marker := range []string{"login", "signin", "logon", "passport"} {
		if strings.Contains(l, marker) {
			return true
		}
	}
	return false
}

// loginWindowURL reads the live page URL; an empty result means the page is
// not available yet.
func loginWindowURL(win *mygo.Window) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v, err := win.Page().EvalContext(ctx, "location.href")
	if err != nil {
		return ""
	}
	return asString(v)
}

func expiresUnix(t time.Time) float64 {
	if t.IsZero() {
		return -1
	}
	return float64(t.Unix())
}

func sameSiteName(s mygo.CookieSameSite) string {
	switch s {
	case mygo.CookieSameSiteStrict:
		return "Strict"
	case mygo.CookieSameSiteNone:
		return "None"
	case mygo.CookieSameSiteLax:
		return "Lax"
	}
	return "Lax"
}

func localTraeStoragePath() (string, error) {
	if p := os.Getenv("TRAE_STORAGE_FILE"); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("TRAE_STORAGE_FILE 指向的文件不存在：%s", p)
		}
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	candidates := []string{
		filepath.Join(home, ".config", "Trae CN", "User", "globalStorage", "storage.json"),
		filepath.Join(home, ".config", "TRAE SOLO CN", "User", "globalStorage", "storage.json"),
		filepath.Join(home, "Library", "Application Support", "Trae CN", "User", "globalStorage", "storage.json"),
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("未找到本机 Trae 登录态，请先在 Trae 客户端登录")
}

// codebuddyAuthCandidates looks where the IDE/plugin stores its plaintext
// auth: CODEBUDDY_AUTH_FILE wins, otherwise the platform config directory.
func codebuddyAuthCandidates() []string {
	var out []string
	if p := os.Getenv("CODEBUDDY_AUTH_FILE"); p != "" {
		out = append(out, p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return out
	}
	const rel = "CodeBuddyExtension/Data/Public/auth/Tencent-Cloud.coding-copilot.info"
	bases := []string{
		filepath.Join(home, ".config"),
		filepath.Join(home, ".local", "share"),
		filepath.Join(home, "Library", "Application Support"),
	}
	if v := os.Getenv("APPDATA"); v != "" {
		bases = append(bases, v)
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		bases = append(bases, v)
	}
	for _, b := range bases {
		out = append(out, filepath.Join(b, rel))
	}
	return out
}

func (a *AccountService) importLocalCodeBuddy(acc Account) error {
	var src string
	for _, p := range codebuddyAuthCandidates() {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			src = p
			break
		}
	}
	if src == "" {
		err := errors.New("未找到本机 CodeBuddy 登录态，请先在 CodeBuddy IDE / 插件登录")
		a.updateConnectResult(acc.ID, "", err)
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		a.updateConnectResult(acc.ID, "", err)
		return err
	}
	if !json.Valid(data) {
		err := errors.New("本机 CodeBuddy 登录态文件不是有效 JSON")
		a.updateConnectResult(acc.ID, "", err)
		return err
	}
	if err := writeFile0600(a.Store.CredentialPath(acc), data); err != nil {
		a.updateConnectResult(acc.ID, "", err)
		return err
	}
	a.updateConnectResult(acc.ID, "已导入本机 CodeBuddy 登录态", nil)
	return nil
}

// importLocalMinimax copies a usable mcode auth file found under
// ~/.minimax/auth into the account directory.
func (a *AccountService) importLocalMinimax(acc Account) (string, error) {
	credPath := a.Store.CredentialPath(acc)
	for _, src := range minimaxAuthCandidates() {
		if err := copyMinimaxAuth(src, credPath); err != nil {
			continue
		}
		// 文件存在不代表 token 可用：refresh token 失效时仍会签到失败，
		// 必须先用 status 验证，避免把坏登录态标记成“已连接”。
		if err := verifyMinimaxCredential(credPath); err != nil {
			continue
		}
		a.updateConnectResult(acc.ID, "已导入 mcode 登录态", nil)
		return "已导入本机 mcode 登录态", nil
	}
	a.updateConnectResult(acc.ID, "", errors.New("未找到可用的 mcode 登录态"))
	return "", errors.New("未找到可用的 mcode 登录态")
}

// verifyMinimaxCredential runs the read-only status check to confirm the
// imported token can actually authenticate.
func verifyMinimaxCredential(credPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	res := minimaxStatusCheck(ctx, credPath)
	switch res.Result {
	case "NO_SESSION", "NO_AUTH", "ERROR", "NETWORK":
		msg := res.Report
		if msg == "" {
			msg = "mcode 登录态不可用"
		}
		return errors.New(msg)
	}
	return nil
}

// startMcodeLogin backs up existing mcode auth, then runs the device-code
// flow and copies the resulting auth file into the account directory.
func (a *AccountService) startMcodeLogin(acc Account) (string, error) {
	backups := backupMinimaxAuth(a.Store)
	bin, err := exec.LookPath("mcode")
	if err != nil {
		msg := "未找到 mcode 命令，无法发起 MiniMax 设备码授权"
		if len(backups) > 0 {
			msg += "（已备份现有登录态：" + strings.Join(backups, ", ") + "）"
		}
		a.updateConnectResult(acc.ID, "", errors.New(msg))
		return "", errors.New(msg)
	}

	credPath := a.Store.CredentialPath(acc)
	accountDir := filepath.Dir(credPath)
	if err := os.MkdirAll(accountDir, 0o700); err != nil {
		return "", err
	}
	// 清掉上次中断留下的临时登录目录。
	if stale, err := filepath.Glob(filepath.Join(accountDir, ".mcode-login-*")); err == nil {
		for _, d := range stale {
			_ = os.RemoveAll(d)
		}
	}
	// 用独立的 MINIMAX_DATA_DIR，避免 mcode 因为全局已有登录态而直接返回
	// “Already signed in”，也避免影响本机其它 mcode 使用。
	tmpDir, err := os.MkdirTemp(accountDir, ".mcode-login-")
	if err != nil {
		return "", err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	cmd := exec.Command(bin, "login", "--no-browser")
	cmd.Env = append(os.Environ(), "MINIMAX_DATA_DIR="+tmpDir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup()
		return "", err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		cleanup()
		return "", err
	}

	urlCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(io.MultiReader(stdout))
		scanner.Buffer(make([]byte, 64*1024), 256*1024)
		for scanner.Scan() {
			if u := firstURL(scanner.Text()); u != "" {
				select {
				case urlCh <- u:
				default:
				}
			}
		}
	}()

	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	go func() {
		defer cleanup()
		deadline := time.NewTimer(5 * time.Minute)
		defer deadline.Stop()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		imported := func() bool {
			src := minimaxAuthFileIn(tmpDir)
			if src == "" || !minimaxAuthUsable(src) {
				return false
			}
			if err := copyMinimaxAuth(src, credPath); err != nil {
				return false
			}
			a.updateConnectResult(acc.ID, "已导入 mcode 登录态", nil)
			return true
		}
		for {
			select {
			case <-deadline.C:
				_ = cmd.Process.Kill()
				a.updateConnectResult(acc.ID, "", errors.New("等待 MiniMax 授权超时，请重试"))
				return
			case <-exited:
				if imported() {
					return
				}
				a.updateConnectResult(acc.ID, "", errors.New("mcode 授权未完成"))
				return
			case <-ticker.C:
				if imported() {
					_ = cmd.Process.Kill()
					return
				}
			}
		}
	}()

	select {
	case u := <-urlCh:
		openAuthWindow("SignHub - MiniMax 授权", u)
		return "已打开 MiniMax 授权窗口，完成授权后会自动导入登录态", nil
	case <-time.After(3 * time.Second):
		return "已启动 MiniMax 设备码授权，请按终端/浏览器提示完成登录", nil
	}
}

// minimaxAuthFileIn finds the auth.json written by an isolated mcode login.
func minimaxAuthFileIn(dir string) string {
	var found string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == "auth.json" {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// minimaxAuthUsable guards against copying a half-written file.
func minimaxAuthUsable(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var doc struct {
		Records map[string]struct {
			AccessToken string  `json:"accessToken"`
			ExpiresAtMs float64 `json:"expiresAtMs"`
		} `json:"records"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return false
	}
	now := float64(time.Now().UnixMilli())
	for _, r := range doc.Records {
		if strings.TrimSpace(r.AccessToken) != "" && r.ExpiresAtMs > now {
			return true
		}
	}
	return false
}

func openAuthWindow(title, url string) {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:  title,
		URL:    url,
		Width:  900,
		Height: 720,
	})
	win.OnClosed(func() {})
	win.Focus()
}

var urlPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

func firstURL(line string) string {
	return urlPattern.FindString(strings.TrimSpace(line))
}

// importCredential asks the user for a JSON file and stores it as the
// account's credential. It is the escape hatch when automatic discovery
// cannot find the platform's login state.
func (a *AccountService) importCredential(acc Account) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "选择登录态文件",
		Filters: []mygo.FileFilter{{Name: "登录态文件", Extensions: []string{"json", "info"}}},
	})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", errors.New("未选择文件")
	}
	src := paths[0]
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if !json.Valid(data) {
		return "", errors.New("选择的文件不是有效 JSON")
	}
	switch acc.Platform {
	case PlatformMinimax:
		err = copyMinimaxAuth(src, a.Store.CredentialPath(acc))
	case PlatformDoubao, PlatformModelscope, PlatformJimeng, PlatformKling:
		var st storageState
		if json.Unmarshal(data, &st) != nil || len(st.Cookies) == 0 {
			return "", errors.New("文件不是 Playwright storage_state（缺少 cookies）")
		}
		err = writeFile0600(a.Store.CredentialPath(acc), data)
	case PlatformTrae:
		err = writeFile0600(a.Store.CredentialPath(acc), data)
	case PlatformCodeBuddy:
		err = writeFile0600(a.Store.CredentialPath(acc), data)
	default:
		err = fmt.Errorf("不支持的平台：%s", acc.Platform)
	}
	if err != nil {
		a.updateConnectResult(acc.ID, "", err)
		return "", err
	}
	a.updateConnectResult(acc.ID, "已导入登录态文件", nil)
	return "已导入登录态文件：" + filepath.Base(src), nil
}

func minimaxAuthCandidates() []string {
	var out []string
	if p := os.Getenv("SIGNHUB_MINIMAX_AUTH"); p != "" {
		out = append(out, p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return out
	}
	root := filepath.Join(home, ".minimax", "auth")
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == "auth.json" || d.Name() == "auth-state.json" {
			out = append(out, path)
		}
		return nil
	})
	return out
}

// bestMinimaxAuthFile returns the candidate holding the latest token.
func bestMinimaxAuthFile() string {
	bestPath := ""
	bestExpiry := float64(0)
	for _, p := range minimaxAuthCandidates() {
		recs, err := readMinimaxRecords(p)
		if err != nil {
			continue
		}
		for _, rec := range recs {
			m, ok := rec.(map[string]any)
			if !ok {
				continue
			}
			if token, _ := m["accessToken"].(string); strings.TrimSpace(token) == "" {
				continue
			}
			exp, _ := m["expiresAtMs"].(float64)
			// 已过期的 token 不能当作可用的续期结果。
			if exp > 0 && exp <= float64(time.Now().UnixMilli()) {
				continue
			}
			if bestPath == "" || exp >= bestExpiry {
				bestPath, bestExpiry = p, exp
			}
		}
	}
	return bestPath
}

func readMinimaxRecords(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	recs, _ := m["records"].(map[string]any)
	if len(recs) == 0 {
		return nil, errors.New("no records")
	}
	return recs, nil
}

// copyMinimaxAuth writes src in the records format the native MiniMax
// adapter reads, remembering the OAuth region for token refresh.
func copyMinimaxAuth(src, dst string) error {
	recs, err := readMinimaxRecords(src)
	if err != nil {
		return err
	}
	hasToken := false
	for _, rec := range recs {
		if m, ok := rec.(map[string]any); ok {
			if token, _ := m["accessToken"].(string); strings.TrimSpace(token) != "" {
				hasToken = true
				break
			}
		}
	}
	if !hasToken {
		return errors.New("登录态里没有 accessToken")
	}
	norm := map[string]any{"schemaVersion": 2, "region": minimaxRegionFromPath(src), "records": recs}
	data, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return err
	}
	return writeFile0600(dst, data)
}

// backupMinimaxAuth copies existing mcode auth files into backups/ before a
// new device-code login can overwrite them.
func backupMinimaxAuth(store *Store) []string {
	var written []string
	for _, src := range minimaxAuthCandidates() {
		data, err := os.ReadFile(src)
		if err != nil || !json.Valid(data) {
			continue
		}
		dst := filepath.Join(store.BackupDir(), fmt.Sprintf("minimax-%d-%s", time.Now().UnixNano(), filepath.Base(src)))
		if err := writeFile0600(dst, data); err != nil {
			continue
		}
		written = append(written, dst)
	}
	return written
}

// updateConnectResult persists the outcome of a connect attempt and tells
// the frontend to refresh.
func (a *AccountService) updateConnectResult(id, note string, err error) {
	acc, ok := a.Store.Get(id)
	if !ok {
		return
	}
	if err != nil {
		acc.Connected = false
		acc.LastError = err.Error()
	} else {
		acc.Connected = true
		acc.NeedsRenewal = false
		acc.LastError = ""
	}
	acc, _ = a.Store.Update(acc)
	emitAccount(acc)
	if err == nil && note != "" {
		emitNotify(fmt.Sprintf("%s：%s", acc.Name, note))
	}
	if err == nil && acc.Platform == PlatformMinimax {
		_, _ = a.refreshProfile(acc.ID)
	}
}
