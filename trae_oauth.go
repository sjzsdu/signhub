package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const (
	traeClientID     = "ono9krqynydwx5"
	traeOAuthHost    = "https://www.trae.cn"
	traeAPIHost      = "https://api.trae.cn"
	traeAuthFileName = "trae.auth.json"
	traeLoginTimeout = 5 * time.Minute
	traeOAuthTimeout = 60 * time.Second
	traeLoginWindowW = 1000
	traeLoginWindowH = 760
)

var errTraeRefreshInvalid = errors.New("trae refresh token invalid")

// traeOAuthCred is the independent login state SignHub owns for one Trae
// account. It is separate from the desktop client's storage.json: the client
// revokes its current session whenever it switches accounts, so copied
// snapshots cannot keep multiple accounts alive.
type traeOAuthCred struct {
	Token           string `json:"token"`
	RefreshToken    string `json:"refreshToken"`
	TokenExpireAt   string `json:"tokenExpireAt,omitempty"`
	RefreshExpireAt string `json:"refreshExpireAt,omitempty"`
	UserID          string `json:"userId"`
	UserName        string `json:"userName,omitempty"`
	Email           string `json:"email,omitempty"`
	Mobile          string `json:"mobile,omitempty"`
	Host            string `json:"host"`
	Region          string `json:"region"`
	DeviceID        string `json:"deviceId"`
	MachineID       string `json:"machineId"`
	// CheckinDeviceID is the independent x-device-id used for daily check-in.
	// Keeping it apart from DeviceID lets each account own a device slot
	// without touching the identity used to refresh the OAuth token.
	CheckinDeviceID string `json:"checkinDeviceId,omitempty"`
	AppVersion      string `json:"appVersion"`
	PackageType     string `json:"packageType"`
	PrivateKeyPEM   string `json:"privateKeyPem"`
	PublicKeyPEM    string `json:"publicKeyPem"`
	CreatedAt       string `json:"createdAt"`
}

func traeAuthPath(credentialPath string) string {
	return filepath.Join(filepath.Dir(credentialPath), traeAuthFileName)
}

func loadTraeAuth(credentialPath string) (*traeOAuthCred, error) {
	data, err := os.ReadFile(traeAuthPath(credentialPath))
	if err != nil {
		return nil, err
	}
	var auth traeOAuthCred
	if err := json.Unmarshal(data, &auth); err != nil {
		return nil, errors.New("Trae 登录凭据损坏")
	}
	if auth.Token == "" || auth.RefreshToken == "" {
		return nil, errors.New("Trae 登录凭据不完整")
	}
	if auth.Host == "" {
		auth.Host = traeAPIHost
	}
	if auth.AppVersion == "" {
		auth.AppVersion = traeDefaultAppVersion
	}
	return &auth, nil
}

func saveTraeAuth(path string, auth *traeOAuthCred) error {
	data, err := json.MarshalIndent(auth, "", "  ")
	if err != nil {
		return err
	}
	return writeFile0600(path, data)
}

type traeDevice struct {
	ID          string
	MachineID   string
	Name        string
	Model       string
	Brand       string
	CPU         string
	OSInfo      string
	OSVersion   string
	AppVersion  string
	PackageType string
}

func (d traeDevice) platformCode() string {
	if strings.HasPrefix(strings.ToUpper(d.PackageType), "SOLO") {
		return "SOLO_PC"
	}
	return "IDE_PC"
}

func (d traeDevice) deviceInfo(publicKeyPEM string) map[string]any {
	return map[string]any{
		"DeviceID":        d.ID,
		"MachineID":       d.MachineID,
		"PlatformCode":    d.platformCode(),
		"DeviceType":      "PC",
		"DeviceName":      d.Name,
		"DeviceModel":     d.Model,
		"ClientVersion":   d.AppVersion,
		"DevicePublicKey": publicKeyPEM,
		"DeviceBrand":     d.Brand,
		"DeviceCPU":       d.CPU,
		"OSInfo":          d.OSInfo,
		"OSVersion":       d.OSVersion,
	}
}

// newTraeDevice keeps a saved SignHub OAuth identity stable. New logins get
// independent IDs instead of reusing the desktop client's identity, because
// registering a new key under that identity can invalidate the client session.
func newTraeDevice(credentialPath string) traeDevice {
	saved, _ := loadTraeAuth(credentialPath)
	product := loadTraeProduct()
	appVersion := strings.TrimSpace(os.Getenv("TRAE_APP_VERSION"))
	if appVersion == "" {
		appVersion = asString(product["appVersion"])
	}
	if appVersion == "" {
		appVersion = traeDefaultAppVersion
	}
	packageType := strings.TrimSpace(os.Getenv("TRAE_PACKAGE_TYPE"))
	if packageType == "" {
		packageType = asString(product["packageType"])
	}
	if packageType == "" {
		packageType = "TRAE_CN"
	}
	host, _ := os.Hostname()
	model := traeDeviceModel()
	d := traeDevice{
		Name:        host,
		Model:       model,
		Brand:       traeDeviceBrand(),
		CPU:         traeCPUModel(),
		OSInfo:      traeOSName(),
		OSVersion:   traeOSVersion(),
		AppVersion:  appVersion,
		PackageType: packageType,
	}
	keepSaved := saved != nil
	if keepSaved {
		// Migrate credentials created by older versions, which copied the
		// desktop IDs and would otherwise keep invalidating the client session.
		if p, err := localTraeStoragePath(); err == nil {
			if st, err := readTraeStorage(p); err == nil {
				desktopID := traeDeviceID(st)
				desktopMachine := asString(st["telemetry.machineId"])
				keepSaved = (desktopID == "" || saved.DeviceID != desktopID) &&
					(desktopMachine == "" || saved.MachineID != desktopMachine)
			}
		}
	}
	if keepSaved {
		d.ID = saved.DeviceID
		d.MachineID = saved.MachineID
	}
	if d.ID == "" {
		d.ID = randomNumericID()
	}
	if d.MachineID == "" {
		sum := sha256.Sum256([]byte(host + d.ID + randomHex(8)))
		d.MachineID = hex.EncodeToString(sum[:])
	}
	return d
}

func (a *traeOAuthCred) device() traeDevice {
	return traeDevice{
		ID:          a.DeviceID,
		MachineID:   a.MachineID,
		Name:        hostName(),
		Model:       traeDeviceModel(),
		Brand:       traeDeviceBrand(),
		CPU:         traeCPUModel(),
		OSInfo:      traeOSName(),
		OSVersion:   traeOSVersion(),
		AppVersion:  a.AppVersion,
		PackageType: a.PackageType,
	}
}

func hostName() string {
	h, _ := os.Hostname()
	return h
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomNumericID() string {
	max := new(big.Int).Exp(big.NewInt(10), big.NewInt(16), nil)
	n, err := rand.Int(rand.Reader, max)
	if err != nil {
		return randomHex(8)
	}
	return fmt.Sprintf("%016d", n.Int64())
}

// randomTraeDeviceID builds a device identity shaped like the Trae client's
// local device id (aha- plus 32 hex chars). Numeric IDs that the client never
// registered are rejected by the check-in service with code 9074.
func randomTraeDeviceID() string {
	return "aha-" + randomHex(16)
}

func isTraeDeviceID(id string) bool {
	return strings.HasPrefix(id, "aha-") && len(id) == len("aha-")+32
}

// ensureTraeCheckinDeviceID returns the per-account device identity sent to
// the check-in API. It is intentionally separate from the OAuth device
// identity: changing the value used in check-in requests must never affect
// token refresh, and every account needs its own device slot.
func ensureTraeCheckinDeviceID(auth *traeOAuthCred) bool {
	if isTraeDeviceID(auth.CheckinDeviceID) {
		return false
	}
	auth.CheckinDeviceID = randomTraeDeviceID()
	return true
}

func traeDeviceBrand() string {
	if v := strings.TrimSpace(os.Getenv("TRAE_DEVICE_BRAND")); v != "" {
		return v
	}
	if data, err := os.ReadFile("/sys/class/dmi/id/sys_vendor"); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v
		}
	}
	return ""
}

func traeCPUModel() string {
	if v := strings.TrimSpace(os.Getenv("TRAE_DEVICE_CPU")); v != "" {
		return v
	}
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "model name") {
			if _, v, ok := strings.Cut(line, ":"); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

func traePluginVersion() string {
	if v := asString(loadTraeProduct()["tronBuildVersion"]); v != "" {
		return v
	}
	return "local"
}

func newTraePKCE() (verifier, challenge string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return
}

func newTraeKeyPair() (privatePEM, publicPEM string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	privatePEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}))
	publicPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	return privatePEM, publicPEM, nil
}

func parseTraePrivateKey(value string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(value))
	if block == nil {
		return nil, errors.New("Trae 设备私钥损坏")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("Trae 设备私钥类型异常")
	}
	return key, nil
}

func buildTraeAuthURL(callback string, d traeDevice, challenge string) string {
	q := url.Values{}
	q.Set("login_version", "1")
	authFrom := "trae"
	if d.platformCode() == "SOLO_PC" {
		authFrom = "solo"
	}
	q.Set("auth_from", authFrom)
	q.Set("login_channel", "native_ide")
	q.Set("plugin_version", traePluginVersion())
	q.Set("auth_type", "local")
	q.Set("client_id", traeClientID)
	q.Set("redirect", "0")
	q.Set("login_trace_id", randomHex(16))
	q.Set("auth_callback_url", callback)
	q.Set("machine_id", d.MachineID)
	q.Set("device_id", d.ID)
	q.Set("x_device_id", d.ID)
	q.Set("x_machine_id", d.MachineID)
	q.Set("x_device_brand", d.Model)
	q.Set("x_device_type", d.OSInfo)
	q.Set("x_os_version", d.OSVersion)
	q.Set("x_env", "")
	q.Set("x_app_version", d.AppVersion)
	q.Set("x_app_type", d.PackageType)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if authFrom == "solo" {
		q.Set("hide_saas_login", "true")
	}
	return traeOAuthHost + "/authorization?" + q.Encode()
}

type traeCallback struct {
	code     string
	userInfo map[string]any
	error    string
}

// parseTraeCallbackQuery mirrors Trae's own /authorize handler: the web page
// may percent-encode the whole query string once more than net/http already
// decodes, so parse both the raw and the once-decoded form.
func parseTraeCallbackQuery(r *http.Request) url.Values {
	raw := r.URL.RawQuery
	candidates := []string{raw}
	if unescaped, err := url.QueryUnescape(raw); err == nil && unescaped != raw {
		candidates = append(candidates, unescaped)
	}
	var merged url.Values
	for _, candidate := range candidates {
		v, err := url.ParseQuery(candidate)
		if err != nil || !traeCallbackKeys(v) {
			continue
		}
		if merged == nil {
			merged = url.Values{}
		}
		for k, vs := range v {
			if _, ok := merged[k]; !ok {
				merged[k] = vs
			}
		}
	}
	if merged == nil {
		return url.Values{}
	}
	return merged
}

// traeCallbackKeys reports whether a parsed query looks like a Trae login
// callback. A double-encoded query parses into one bogus key and is skipped.
func traeCallbackKeys(v url.Values) bool {
	for _, k := range []string{
		"authCodeInfo", "auth_code_info", "code", "userInfo", "userJwt",
		"credential", "error", "error_msg", "error_code", "error_description",
	} {
		if _, ok := v[k]; ok {
			return true
		}
	}
	return false
}

// traeAuthCodeFromValues pulls the authorization code out of the callback.
// The standard login flow returns authCodeInfo (a JSON object with AuthCode);
// plain code parameters are kept as a fallback.
func traeAuthCodeFromValues(q url.Values) string {
	if raw := firstNonEmpty(q.Get("authCodeInfo"), q.Get("auth_code_info")); raw != "" {
		if code := traeAuthCodeFromJSON(raw); code != "" {
			return code
		}
	}
	return firstNonEmpty(q.Get("code"), q.Get("AuthCode"), q.Get("auth_code"))
}

func traeAuthCodeFromJSON(raw string) string {
	candidates := []string{raw}
	if unescaped, err := url.QueryUnescape(raw); err == nil && unescaped != raw {
		candidates = append(candidates, unescaped)
	}
	for _, c := range candidates {
		var m map[string]any
		if json.Unmarshal([]byte(c), &m) != nil {
			continue
		}
		if code := firstNonEmpty(asString(m["AuthCode"]), asString(m["authCode"]), asString(m["code"])); code != "" {
			return code
		}
	}
	return ""
}

func traeUserInfoFromValues(q url.Values) map[string]any {
	raw := q.Get("userInfo")
	if raw == "" {
		return nil
	}
	candidates := []string{raw}
	if unescaped, err := url.QueryUnescape(raw); err == nil && unescaped != raw {
		candidates = append(candidates, unescaped)
	}
	for _, c := range candidates {
		var m map[string]any
		if json.Unmarshal([]byte(c), &m) == nil {
			return m
		}
	}
	return nil
}

// startTraeLogin opens Trae's own authorization page and waits for the code
// on a loopback callback. Each account gets an independent session, so the
// desktop client switching accounts no longer invalidates the others.
func (a *AccountService) startTraeLogin(acc Account) (string, error) {
	credPath := a.Store.CredentialPath(acc)
	authPath := traeAuthPath(credPath)
	host := traeAPIHost
	if existing, err := loadTraeAuth(credPath); err == nil && existing.Host != "" {
		host = existing.Host
	}
	device := newTraeDevice(credPath)
	privatePEM, publicPEM, err := newTraeKeyPair()
	if err != nil {
		return "", err
	}
	verifier, challenge := newTraePKCE()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", errors.New("无法启动本地登录回调：" + err.Error())
	}
	callback := fmt.Sprintf("http://127.0.0.1:%d/authorize", ln.Addr().(*net.TCPAddr).Port)
	authURL := buildTraeAuthURL(callback, device, challenge)

	codeCh := make(chan traeCallback, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := parseTraeCallbackQuery(r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if len(q) == 0 {
			// A stray request to the callback path is not the login result;
			// keep waiting for the real one instead of failing the login.
			log.Printf("trae login: ignoring callback with no login params")
			_, _ = w.Write([]byte("<!doctype html><meta charset=\"utf-8\"><body style=\"font-family:system-ui;padding:40px\"><h2>等待登录完成…</h2></body>"))
			return
		}
		cb := traeCallback{
			code:     traeAuthCodeFromValues(q),
			userInfo: traeUserInfoFromValues(q),
		}
		if cb.code == "" {
			cb.error = q.Get("error_description")
			if cb.error == "" {
				cb.error = q.Get("error_msg")
			}
			if cb.error == "" {
				cb.error = q.Get("error")
			}
			if cb.error == "" && q.Get("error_code") != "" {
				cb.error = "登录失败（error_code " + q.Get("error_code") + "）"
			}
		}
		keys := make([]string, 0, len(q))
		for k := range q {
			keys = append(keys, k)
		}
		log.Printf("trae login: callback keys=%v code=%t", keys, cb.code != "")
		select {
		case codeCh <- cb:
		default:
		}
		_, _ = w.Write([]byte("<!doctype html><meta charset=\"utf-8\"><body style=\"font-family:system-ui;padding:40px\"><h2>登录完成</h2><p>可以关闭此窗口，返回 SignHub。</p></body>"))
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	log.Printf("trae login: callback %s device=%s", callback, device.ID)

	sess := mygo.NewSession("trae-login-" + acc.ID)
	_ = sess.Cookies.Clear()
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:  fmt.Sprintf("SignHub - 登录 Trae（%s）", acc.Name),
		URL:    authURL,
		Width:  traeLoginWindowW,
		Height: traeLoginWindowH,
		Page:   mygo.PageOptions{Session: sess},
	})
	win.Focus()

	closed := make(chan struct{})
	var closeOnce sync.Once
	win.OnClosed(func() { closeOnce.Do(func() { close(closed) }) })

	go func() {
		defer win.Close()
		defer srv.Close()
		defer sess.Cookies.Clear()
		var cb traeCallback
		select {
		case cb = <-codeCh:
		case <-closed:
			a.updateConnectResult(acc.ID, "", errors.New("登录窗口已关闭，未完成 Trae 登录"))
			return
		case <-time.After(traeLoginTimeout):
			a.updateConnectResult(acc.ID, "", errors.New("等待 Trae 登录超时，请重试"))
			return
		}
		if cb.error != "" {
			log.Printf("trae login: callback error: %s", cb.error)
			a.updateConnectResult(acc.ID, "", errors.New(cb.error))
			return
		}
		if cb.code == "" {
			a.updateConnectResult(acc.ID, "", errors.New("Trae 未返回授权码"))
			return
		}
		log.Printf("trae login: got authorization code")
		time.Sleep(800 * time.Millisecond)

		ctx, cancel := context.WithTimeout(context.Background(), traeOAuthTimeout)
		defer cancel()
		result, err := traeExchangeAuthCode(ctx, host, cb.code, verifier, device, publicPEM, device.AppVersion)
		if err != nil {
			log.Printf("trae login: exchange failed: %v", err)
			a.updateConnectResult(acc.ID, "", err)
			return
		}
		cred := &traeOAuthCred{
			Token:           asString(result["Token"]),
			RefreshToken:    asString(result["RefreshToken"]),
			TokenExpireAt:   asString(result["TokenExpireAt"]),
			RefreshExpireAt: asString(result["RefreshExpireAt"]),
			UserID:          asString(result["UserID"]),
			Host:            host,
			Region:          asString(result["AIRegion"]),
			DeviceID:        device.ID,
			MachineID:       device.MachineID,
			CheckinDeviceID: randomTraeDeviceID(),
			AppVersion:      device.AppVersion,
			PackageType:     device.PackageType,
			PrivateKeyPEM:   privatePEM,
			PublicKeyPEM:    publicPEM,
			CreatedAt:       time.Now().Format(time.RFC3339),
		}
		if cred.Token == "" || cred.RefreshToken == "" {
			a.updateConnectResult(acc.ID, "", errors.New("Trae 登录返回的凭据不完整"))
			return
		}
		if cred.Region == "" {
			cred.Region = "CN"
		}

		info, _ := traeGetUserInfo(ctx, host, cred.Token, cred.Region, cred.AppVersion, device)
		cred.UserID = firstNonEmpty(asString(info["UserID"]), asString(cb.userInfo["UserID"]), cred.UserID)
		cred.UserName = firstNonEmpty(
			asString(info["ScreenName"]),
			asString(cb.userInfo["ScreenName"]),
			asString(cb.userInfo["UserName"]),
		)
		cred.Email = firstNonEmpty(
			asString(info["NonPlainTextEmail"]),
			asString(cb.userInfo["NonPlainTextEmail"]),
			asString(cb.userInfo["Email"]),
		)
		cred.Mobile = firstNonEmpty(
			asString(info["NonPlainTextMobile"]),
			asString(cb.userInfo["NonPlainTextMobile"]),
			asString(cb.userInfo["Mobile"]),
		)

		// Refuse to overwrite an existing account with a different login.
		if expected := traeExistingUserID(credPath); expected != "" && cred.UserID != "" && expected != cred.UserID {
			a.updateConnectResult(acc.ID, "", fmt.Errorf(
				"当前登录的 Trae 账号（%s）与这个账号原来的登录态不一致，请在 Trae 登录页切换到正确的账号后重试",
				firstNonEmpty(cred.UserName, cred.Mobile, cred.Email, cred.UserID)))
			return
		}
		if err := saveTraeAuth(authPath, cred); err != nil {
			a.updateConnectResult(acc.ID, "", err)
			return
		}
		log.Printf("trae login: saved credential user=%s", cred.UserID)
		if fresh, ok := a.Store.Get(acc.ID); ok {
			fresh.DisplayName = firstNonEmpty(cred.UserName, cred.Mobile, cred.Email)
			fresh.Identifier = firstNonEmpty(cred.Mobile, cred.Email)
			fresh.ProfileUpdatedAt = time.Now().Format(time.RFC3339)
			if updated, err := a.Store.Update(fresh); err == nil {
				emitAccount(updated)
			}
		}
		a.updateConnectResult(acc.ID, "Trae 登录成功", nil)
	}()

	return "已打开 Trae 登录窗口，请完成登录；登录成功后会自动保存", nil
}

func traeExistingUserID(credentialPath string) string {
	if auth, err := loadTraeAuth(credentialPath); err == nil && auth.UserID != "" {
		return auth.UserID
	}
	if st, err := readTraeStorage(credentialPath); err == nil {
		if auth, err := traeDecryptAuth(asString(st["iCubeAuthInfo://icube.cloudide"])); err == nil {
			return asString(auth["userId"])
		}
	}
	return ""
}

func traeExchangeAuthCode(ctx context.Context, host, code, verifier string, d traeDevice, publicPEM, appVersion string) (map[string]any, error) {
	payload := map[string]any{
		"ClientID":     traeClientID,
		"AuthCode":     code,
		"CodeVerifier": verifier,
		"DeviceInfo":   d.deviceInfo(publicPEM),
		"IDEVersion":   appVersion,
	}
	return traeExchange(ctx, host, payload, appVersion)
}

func exchangeTraeRefreshToken(ctx context.Context, auth *traeOAuthCred) (map[string]any, error) {
	key, err := parseTraePrivateKey(auth.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	ts := time.Now().Unix()
	nonce := randomHex(16)
	message := fmt.Sprintf("POST\n/trae/api/v3/oauth/ExchangeToken\n%s\n%s\n%d\n%s",
		traeClientID, auth.RefreshToken, ts, nonce)
	sum := sha256.Sum256([]byte(message))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"ClientID":     traeClientID,
		"ClientSecret": "",
		"RefreshToken": auth.RefreshToken,
		"DeviceInfo":   auth.device().deviceInfo(auth.PublicKeyPEM),
		"DeviceProof": map[string]any{
			"Signature": base64.StdEncoding.EncodeToString(sig),
			"Timestamp": ts,
			"Nonce":     nonce,
		},
		"IDEVersion": auth.AppVersion,
	}
	return traeExchange(ctx, auth.Host, payload, auth.AppVersion)
}

func traeExchange(ctx context.Context, host string, payload map[string]any, appVersion string) (map[string]any, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"Content-Type":   "application/json",
		"x-app-version":  appVersion,
		"x-device-type":  traeOSName(),
		"x-os-version":   traeOSVersion(),
		"x-device-brand": traeDeviceModel(),
	}
	status, resp, err := traePost(ctx, strings.TrimRight(host, "/")+"/trae/api/v3/oauth/ExchangeToken", headers, body)
	if err != nil {
		return nil, errors.New("Trae 登录请求失败：" + err.Error())
	}
	if status == 401 || status == 403 {
		return nil, errTraeRefreshInvalid
	}
	code, message := traeAPIError(resp)
	if status != 200 || resp == nil {
		return nil, fmt.Errorf("Trae 登录接口异常（HTTP %d）", status)
	}
	if code != 0 {
		if code == 401 || code == 403 || code == 4014 || code == 1001 ||
			strings.Contains(strings.ToLower(message), "refresh token is invalid") {
			return nil, errTraeRefreshInvalid
		}
		return nil, fmt.Errorf("Trae 登录失败（code %d）：%s", code, truncate(message, 160))
	}
	result := asMap(resp["Result"])
	if result == nil {
		return nil, errors.New("Trae 登录接口没有返回凭据")
	}
	return result, nil
}

func refreshTraeAuth(ctx context.Context, path string, auth *traeOAuthCred) error {
	result, err := exchangeTraeRefreshToken(ctx, auth)
	if err != nil {
		return err
	}
	token := asString(result["Token"])
	refresh := asString(result["RefreshToken"])
	if token == "" || refresh == "" {
		return errors.New("Trae 刷新接口返回的凭据不完整")
	}
	auth.Token = token
	auth.RefreshToken = refresh
	if v := asString(result["TokenExpireAt"]); v != "" {
		auth.TokenExpireAt = v
	}
	if v := asString(result["RefreshExpireAt"]); v != "" {
		auth.RefreshExpireAt = v
	}
	if v := asString(result["UserID"]); v != "" {
		auth.UserID = v
	}
	if v := asString(result["AIRegion"]); v != "" {
		auth.Region = v
	}
	return saveTraeAuth(path, auth)
}

func traeGetUserInfo(ctx context.Context, host, token, region, appVersion string, d traeDevice) (map[string]any, error) {
	body, _ := json.Marshal(map[string]any{"ReqSource": "IDE", "IDEVersion": appVersion})
	headers := map[string]string{
		"Content-Type":   "application/json",
		"Authorization":  "Cloud-IDE-JWT " + token,
		"X-User-Region":  region,
		"x-app-version":  appVersion,
		"x-device-type":  traeOSName(),
		"x-os-version":   traeOSVersion(),
		"x-device-brand": traeDeviceModel(),
		"x-device-id":    d.ID,
	}
	status, resp, err := traePost(ctx, strings.TrimRight(host, "/")+"/cloudide/api/v3/trae/GetUserInfo", headers, body)
	if err != nil {
		return nil, err
	}
	if status != 200 || resp == nil {
		return nil, fmt.Errorf("HTTP %d", status)
	}
	result := asMap(resp["Result"])
	if result == nil {
		return nil, errors.New("没有返回用户信息")
	}
	return result, nil
}

func traeAPIError(resp map[string]any) (int, string) {
	if resp == nil {
		return 0, ""
	}
	if meta := asMap(resp["ResponseMetadata"]); meta != nil {
		if e := asMap(meta["Error"]); e != nil {
			code, _ := asInt(e["Code"])
			if code != 0 || asString(e["Message"]) != "" {
				return code, asString(e["Message"])
			}
		}
	}
	code, _ := asInt(resp["code"])
	msg := asString(resp["message"])
	if msg == "" {
		msg = asString(resp["Message"])
	}
	return code, msg
}
