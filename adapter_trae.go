package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Key derivation tables of the Trae client. They are fixed values of the
// iCubeAuthInfo format, not secrets.
var (
	traeTableA = []byte{
		82, 9, 106, 213, 48, 54, 165, 56, 191, 64, 163, 158, 129, 243, 215, 251,
		124, 227, 57, 130, 155, 47, 255, 135, 52, 142, 67, 68, 196, 222, 233, 203,
		84, 123, 148, 50, 166, 194, 35, 61, 238, 76, 149, 11, 66, 250, 195, 78,
		8, 46, 161, 102, 40, 217, 36, 178, 118, 91, 162, 73, 109, 139, 209, 37,
	}
	traeTableB = []byte{
		31, 221, 168, 51, 136, 7, 199, 49, 177, 18, 16, 89, 39, 128, 236, 95,
		96, 81, 127, 169, 25, 181, 74, 13, 45, 229, 122, 159, 147, 201, 156, 239,
		160, 224, 59, 77, 174, 42, 245, 176, 200, 235, 187, 60, 131, 83, 153, 97,
		23, 43, 4, 126, 186, 119, 214, 38, 225, 105, 20, 99, 85, 33, 12, 125,
	}
)

const (
	traeDefaultAppVersion = "3.4.4"
	traeRequestTimeout    = 30 * time.Second
)

func runTraeAdapter(parent context.Context, credentialPath string) AdapterResult {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()

	// SignHub-owned OAuth credentials are independent of the desktop client,
	// so they survive the client switching between accounts.
	if auth, err := loadTraeAuth(credentialPath); err == nil {
		return runTraeOAuth(ctx, credentialPath, auth)
	}

	storage, err := readTraeStorage(credentialPath)
	if err != nil {
		return AdapterResult{Result: "NO_AUTH", Report: err.Error()}
	}
	enc := asString(storage["iCubeAuthInfo://icube.cloudide"])
	if enc == "" {
		return AdapterResult{Result: "NO_AUTH", Report: "登录态中无 Trae 凭据，请先在 Trae 客户端登录"}
	}
	auth, err := traeDecryptAuth(enc)
	if err != nil {
		return AdapterResult{Result: "NO_AUTH", Report: "解密 Trae 登录态失败：" + err.Error()}
	}
	token := asString(auth["token"])
	if token == "" {
		return AdapterResult{Result: "NO_SESSION", Report: "登录态中没有 token，请重新登录 Trae 客户端"}
	}
	if expiry := asString(auth["expiredAt"]); expiry != "" {
		if t, err := time.Parse(time.RFC3339, strings.Replace(expiry, "Z", "+00:00", 1)); err == nil && t.Before(time.Now()) {
			return AdapterResult{Result: "NO_SESSION", Report: "token 已过期，打开 Trae 客户端会自动刷新"}
		}
	}

	region := "CN"
	if ur := asMap(auth["userRegion"]); ur != nil {
		if v := asString(ur["region"]); v != "" {
			region = v
		}
	}
	host := strings.TrimRight(asString(auth["host"]), "/")
	if host == "" {
		host = "https://api.trae.cn"
	}
	if v := strings.TrimSpace(os.Getenv("TRAE_API_HOST")); v != "" {
		host = strings.TrimRight(v, "/")
	}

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
	reqSource := 1
	switch strings.ToUpper(packageType) {
	case "SOLO_CN", "SOLO_I18N", "SOLO_CN_ENTERPRISE":
		reqSource = 2
	}
	if v := strings.TrimSpace(os.Getenv("TRAE_REQ_SOURCE")); v != "" {
		if _, err := fmt.Sscanf(v, "%d", &reqSource); err != nil {
			reqSource = 1
		}
	}

	deviceID := traeDeviceID(storage)
	if deviceID == "" {
		return AdapterResult{
			Result: "NO_AUTH",
			Report: "未取到 x-device-id（登录态里没有 icube-dc 记录），请先登录 Trae 客户端",
		}
	}
	diag := map[string]any{
		"auth_mode":     "legacy",
		"app_version":   appVersion,
		"package_type":  packageType,
		"req_source":    reqSource,
		"os_name":       traeOSName(),
		"device_model":  traeDeviceModel(),
		"device_id_set": true,
	}
	return traeSignin(ctx, host, token, deviceID, region, appVersion, packageType, reqSource, diag)
}

// traeSignin performs the status/claim calls with the given token. It is
// shared by legacy storage blobs and SignHub-owned OAuth credentials.
func traeSignin(ctx context.Context, host, token, deviceID, region, appVersion, packageType string, reqSource int, diag map[string]any) AdapterResult {
	headers := map[string]string{
		"Content-Type":           "application/json",
		"Authorization":          "Cloud-IDE-JWT " + token,
		"x-device-brand":         traeDeviceModel(),
		"x-device-type":          traeOSName(),
		"x-os-version":           traeOSVersion(),
		"x-app-version":          appVersion,
		"x-rust-request-timeout": "30000",
		"x-device-id":            deviceID,
	}
	if region != "" {
		headers["X-User-Region"] = region
	}
	body, _ := json.Marshal(map[string]any{"req_source": reqSource})

	status, sbody, err := traePost(ctx, host+"/trae/api/v2/ug/checkin_credits/status", headers, body)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "网络不可达，签到跳过（" + err.Error() + "）", Diag: diag}
	}
	if status == 401 || status == 403 {
		return AdapterResult{Result: "NO_SESSION", Report: fmt.Sprintf("登录态已失效（HTTP %d），请重新登录 Trae", status), Diag: diag}
	}
	if status != 200 || sbody == nil {
		return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("状态接口异常（HTTP %d）", status), Diag: diag}
	}
	statusCode, hasCode := asInt(sbody["code"])
	message := asString(sbody["message"])
	if hasCode && statusCode != 0 {
		if statusCode == 401 || statusCode == 403 || statusCode == 4014 || statusCode == 1001 ||
			strings.Contains(strings.ToLower(message), "not able to authenticate") {
			return AdapterResult{Result: "NO_SESSION", Report: fmt.Sprintf("登录态无法鉴权（code %d），请重新登录 Trae", statusCode), Diag: diag}
		}
		return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("状态接口返回错误（code %d）：%s", statusCode, truncate(message, 160)), Diag: diag}
	}
	if !asBool(sbody["enable"]) {
		return AdapterResult{Result: "INACTIVE", Report: "Trae 签到活动未开启", Diag: diag}
	}

	creditsNow, hasCredits := asInt(sbody["credits"])
	var credits *int
	if hasCredits {
		credits = intPtr(creditsNow)
	}
	suffix := ""
	if credits != nil {
		suffix = fmt.Sprintf("（当前积分 %d）", *credits)
	}
	if asBool(sbody["checked_in"]) {
		return AdapterResult{Result: "ALREADY", Report: "今日已签过" + suffix, Credits: credits, Diag: diag}
	}
	// Trae limits check-in to one account per device per day. When the device
	// quota is already used, claiming would only return 9095; report it
	// directly so the account is not marked as retryable.
	if asBool(sbody["did_checked_in"]) {
		return AdapterResult{
			Result:  "DEVICE_LIMIT",
			Report:  "本机设备今日已被其他 Trae 账号签到，本账号今日无法获得积分（Trae 按设备每日仅一次）",
			Credits: credits,
			Diag:    diag,
		}
	}

	ccode, cbody, err := traePost(ctx, host+"/trae/api/v2/ug/checkin_credits/claim", headers, body)
	if err != nil {
		return AdapterResult{Result: "NETWORK", Report: "领取请求未能送达，下次自动重试（" + err.Error() + "）", Diag: diag}
	}
	if ccode == 401 || ccode == 403 {
		return AdapterResult{Result: "NO_SESSION", Report: fmt.Sprintf("登录态已失效（HTTP %d），请重新登录 Trae", ccode), Diag: diag}
	}
	code, _ := asInt(cbody["code"])
	if ccode == 200 && cbody != nil && code == 0 {
		data := asMap(cbody["data"])
		got, hasGot := asInt(data["credits"])
		gotValue := creditsNow
		if hasGot {
			gotValue = got
		}
		earned := 0
		if hasGot && hasCredits && got > creditsNow {
			earned = got - creditsNow
		}
		report := "签到成功"
		if earned > 0 {
			report = fmt.Sprintf("成功领取 %d 积分", earned)
		}
		tail := ""
		if hasGot || hasCredits {
			tail = fmt.Sprintf("（当前积分 %d）", gotValue)
		}
		res := AdapterResult{Result: "CLAIMED", Report: report + tail, Credits: intPtr(gotValue), Diag: diag}
		if earned > 0 {
			res.Earned = intPtr(earned)
		}
		return res
	}
	msg := asString(cbody["message"])
	if msg == "" && cbody != nil {
		raw, _ := json.Marshal(cbody)
		msg = string(raw)
	}
	msg = truncate(msg, 160)
	if code == 9095 || strings.Contains(msg, "设备今日已经签到") {
		return AdapterResult{
			Result:  "DEVICE_LIMIT",
			Report:  "当前设备今日已签到，本账号今日未获得积分（同设备每日仅一次机会）",
			Credits: credits,
			Diag:    diag,
		}
	}
	if code == 9074 {
		// Deterministic device rejection, not a transient throttle: retrying
		// with the same x-device-id always returns 9074, so it is not retryable.
		return AdapterResult{
			Result:  "DEVICE_REJECTED",
			Report:  fmt.Sprintf("Trae 拒绝了当前设备身份（code 9074：%s），本次未领取；可在 SignHub 重新登录该账号以重建设备身份", msg),
			Credits: credits,
			Diag:    diag,
		}
	}
	return AdapterResult{Result: "ERROR", Report: fmt.Sprintf("领取失败：%s（HTTP %d）", msg, ccode), Diag: diag}
}

// runTraeOAuth refreshes the SignHub-owned token, then signs in. Refreshing
// on every run also rotates the refresh token so the session stays alive.
func runTraeOAuth(ctx context.Context, credentialPath string, auth *traeOAuthCred) AdapterResult {
	diag := map[string]any{
		"auth_mode":    "oauth",
		"app_version":  auth.AppVersion,
		"package_type": auth.PackageType,
		"host":         auth.Host,
		"user":         firstNonEmpty(auth.UserName, auth.Mobile, auth.Email),
	}
	// Every account gets its own check-in device slot. Older credentials have
	// none, so create and persist one before refreshing.
	if ensureTraeCheckinDeviceID(auth) {
		diag["checkin_device_created"] = true
		if err := saveTraeAuth(traeAuthPath(credentialPath), auth); err != nil {
			return AdapterResult{Result: "ERROR", Report: "保存 Trae 设备身份失败：" + err.Error(), Diag: diag}
		}
	}
	if err := refreshTraeAuth(ctx, traeAuthPath(credentialPath), auth); err != nil {
		if errors.Is(err, errTraeRefreshInvalid) {
			return AdapterResult{Result: "NO_SESSION", Report: "Trae 独立登录态已失效，请在 SignHub 中重新登录该账号", Diag: diag}
		}
		return AdapterResult{Result: "NETWORK", Report: "刷新 Trae 登录态失败：" + err.Error(), Diag: diag}
	}
	reqSource := 1
	if strings.HasPrefix(strings.ToUpper(auth.PackageType), "SOLO") {
		reqSource = 2
	}
	region := auth.Region
	if region == "" {
		region = "CN"
	}
	host := auth.Host
	if host == "" {
		host = traeAPIHost
	}
	return traeSignin(ctx, host, auth.Token, auth.CheckinDeviceID, region, auth.AppVersion, auth.PackageType, reqSource, diag)
}

func readTraeStorage(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("读取 Trae 登录态失败：" + err.Error())
	}
	var storage map[string]any
	if err := json.Unmarshal(data, &storage); err != nil {
		return nil, errors.New("Trae 登录态文件不是有效 JSON")
	}
	return storage, nil
}

// traeDecryptAuth decrypts the iCubeAuthInfo blob with AES-128-CBC. The
// plaintext has a 64-byte prefix before the JSON object.
func traeDecryptAuth(value string) (map[string]any, error) {
	blob, err := traeDecodeBase64(value)
	if err != nil {
		return nil, err
	}
	if len(blob) < 39 {
		return nil, errors.New("凭据长度异常")
	}
	sha := sha512.Sum512(blob[6:38])
	xor := make([]byte, len(traeTableA))
	for i := range xor {
		xor[i] = traeTableA[i] ^ traeTableB[i]
	}
	h := sha512.New()
	h.Write(sha[:])
	h.Write(xor)
	sum := h.Sum(nil)
	key, iv := sum[:16], sum[16:32]

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	ciphertext := blob[38:]
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("密文长度异常")
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ciphertext)
	if pad := int(plain[len(plain)-1]); pad > 0 && pad <= aes.BlockSize && pad <= len(plain) {
		plain = plain[:len(plain)-pad]
	}
	if len(plain) <= 64 {
		return nil, errors.New("明文长度异常")
	}
	var auth map[string]any
	if err := json.Unmarshal(plain[64:], &auth); err != nil {
		return nil, errors.New("解析登录态 JSON 失败")
	}
	return auth, nil
}

func traeDecodeBase64(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if b, err := base64.StdEncoding.DecodeString(value); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(value); err == nil {
		return b, nil
	}
	return nil, errors.New("凭据不是有效的 base64")
}

func traeDeviceID(storage map[string]any) string {
	for key := range storage {
		if strings.HasPrefix(key, "iCubeAuthInfo://icube-dc:") {
			if id := strings.TrimPrefix(key, "iCubeAuthInfo://icube-dc:"); id != "" {
				return id
			}
		}
	}
	return asString(storage["telemetry.devDeviceId"])
}

func loadTraeProduct() map[string]any {
	candidates := []string{
		"/usr/share/trae-cn/resources/app/product.json",
		"/opt/Trae-CN/resources/app/product.json",
		"/usr/lib/trae-cn/resources/app/product.json",
		"/Applications/Trae CN.app/Contents/Resources/app/product.json",
		"/Applications/TRAE SOLO CN.app/Contents/Resources/app/product.json",
	}
	if v := os.Getenv("TRAE_PRODUCT_JSON"); v != "" {
		candidates = append([]string{v}, candidates...)
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		for _, name := range []string{"Trae CN", "TRAE SOLO CN"} {
			candidates = append(candidates, filepath.Join(local, "Programs", name, "resources", "app", "product.json"))
		}
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var product map[string]any
		if json.Unmarshal(data, &product) == nil {
			return product
		}
	}
	return map[string]any{}
}

func traeOSName() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	case "windows":
		return "windows"
	}
	return runtime.GOOS
}

func traeOSVersion() string {
	switch runtime.GOOS {
	case "linux":
		for _, path := range []string{"/etc/os-release", "/usr/lib/os-release"} {
			if v := readOSReleaseField(path, "PRETTY_NAME"); v != "" {
				return v
			}
		}
		return "Linux"
	case "darwin":
		if out, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
			if v := strings.TrimSpace(string(out)); v != "" {
				return "macOS " + v
			}
		}
		return "macOS"
	}
	return runtime.GOOS
}

func readOSReleaseField(path, field string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, field+"=") {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, field+"=")), `"`)
		}
	}
	return ""
}

func traeDeviceModel() string {
	if v := strings.TrimSpace(os.Getenv("TRAE_DEVICE_MODEL")); v != "" {
		return v
	}
	switch runtime.GOOS {
	case "linux":
		for _, path := range []string{
			"/sys/class/dmi/id/product_name",
			"/sys/class/dmi/id/board_name",
			"/sys/class/dmi/id/product_version",
		} {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			v := strings.TrimSpace(string(data))
			lower := strings.ToLower(v)
			if v != "" && lower != "none" && lower != "to be filled by o.e.m." && lower != "default string" {
				return v
			}
		}
	case "darwin":
		if out, err := exec.Command("sysctl", "-n", "hw.model").Output(); err == nil {
			if v := strings.TrimSpace(string(out)); v != "" {
				return v
			}
		}
	}
	return runtime.GOARCH
}

func traePost(ctx context.Context, url string, headers map[string]string, body []byte) (int, map[string]any, error) {
	resp, err := doJSONRequest(ctx, "POST", url, headers, body, traeRequestTimeout)
	if err != nil {
		return -1, nil, err
	}
	return resp.Status, resp.Body, nil
}
