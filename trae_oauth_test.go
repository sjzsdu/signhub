package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildTraeAuthURL(t *testing.T) {
	d := traeDevice{
		ID:          "2398506263257290",
		MachineID:   "abc123",
		Model:       "MacBookPro15,1",
		OSInfo:      "linux",
		OSVersion:   "6.14",
		AppVersion:  "3.4.13",
		PackageType: "TRAE_CN",
	}
	raw := buildTraeAuthURL("http://127.0.0.1:45678/authorize", d, "challenge-value")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "www.trae.cn" || u.Path != "/authorization" {
		t.Fatalf("unexpected url: %s", raw)
	}
	checks := map[string]string{
		"client_id":             traeClientID,
		"auth_callback_url":     "http://127.0.0.1:45678/authorize",
		"device_id":             d.ID,
		"machine_id":            d.MachineID,
		"x_app_version":         d.AppVersion,
		"x_app_type":            d.PackageType,
		"code_challenge":        "challenge-value",
		"code_challenge_method": "S256",
		"login_channel":         "native_ide",
		"auth_type":             "local",
	}
	for k, want := range checks {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if q.Get("login_trace_id") == "" {
		t.Error("login_trace_id is empty")
	}
}

func TestTraePKCE(t *testing.T) {
	verifier, challenge := newTraePKCE()
	if len(verifier) < 43 || len(verifier) > 128 {
		t.Fatalf("unexpected verifier length: %d", len(verifier))
	}
	if strings.ContainsAny(verifier, "+/=") || strings.ContainsAny(challenge, "+/=") {
		t.Fatal("PKCE values must be base64url without padding")
	}
	if verifier == challenge {
		t.Fatal("challenge must be a hash of the verifier")
	}
}

func TestTraeCallbackParsing(t *testing.T) {
	info := `{"AuthCode":"code-123","UserTag":"cn"}`
	user := `{"UserID":"u1","ScreenName":"Amy"}`
	query := url.Values{
		"authCodeInfo": {info},
		"userInfo":     {user},
	}.Encode()

	cases := map[string]string{
		"single encoded": query,
		// The authorization page may encode the whole query string once more.
		"double encoded": url.QueryEscape(query),
	}
	for name, raw := range cases {
		req := httptest.NewRequest("GET", "/authorize?"+raw, nil)
		q := parseTraeCallbackQuery(req)
		if got := traeAuthCodeFromValues(q); got != "code-123" {
			t.Errorf("%s: code = %q", name, got)
		}
		u := traeUserInfoFromValues(q)
		if asString(u["UserID"]) != "u1" || asString(u["ScreenName"]) != "Amy" {
			t.Errorf("%s: userInfo = %v", name, u)
		}
	}
}

func TestTraeCallbackPlainCode(t *testing.T) {
	req := httptest.NewRequest("GET", "/authorize?code=plain", nil)
	if got := traeAuthCodeFromValues(parseTraeCallbackQuery(req)); got != "plain" {
		t.Fatalf("code = %q", got)
	}
}

func TestTraeAuthSaveLoad(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "account", "trae.storage.json")
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	auth := &traeOAuthCred{
		Token:         "token",
		RefreshToken:  "refresh",
		UserID:        "42",
		Host:          traeAPIHost,
		DeviceID:      "dev",
		MachineID:     "machine",
		AppVersion:    "3.4.13",
		PackageType:   "TRAE_CN",
		PrivateKeyPEM: "private",
		PublicKeyPEM:  "public",
	}
	if err := saveTraeAuth(traeAuthPath(credPath), auth); err != nil {
		t.Fatal(err)
	}
	got, err := loadTraeAuth(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Token != auth.Token || got.RefreshToken != auth.RefreshToken || got.UserID != auth.UserID {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	info, err := os.Stat(traeAuthPath(credPath))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credential permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestNewTraeDeviceDoesNotReuseDesktopIdentity(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "account-a", "trae.storage.json")
	storage := []byte(`{"telemetry.devDeviceId":"desktop-device","telemetry.machineId":"desktop-machine"}`)
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credPath, storage, 0o600); err != nil {
		t.Fatal(err)
	}

	a := newTraeDevice(credPath)
	b := newTraeDevice(filepath.Join(dir, "account-b", "trae.storage.json"))
	if a.ID == "" || a.MachineID == "" {
		t.Fatal("new OAuth device identity is incomplete")
	}
	if a.ID == "desktop-device" || a.MachineID == "desktop-machine" {
		t.Fatalf("OAuth reused the desktop identity: %+v", a)
	}
	if a.ID == b.ID || a.MachineID == b.MachineID {
		t.Fatal("different SignHub accounts received the same device identity")
	}
}

func TestNewTraeDeviceKeepsSavedIdentity(t *testing.T) {
	credPath := filepath.Join(t.TempDir(), "account", "trae.storage.json")
	auth := &traeOAuthCred{
		Token: "token", RefreshToken: "refresh", Host: traeAPIHost,
		DeviceID: "saved-device", MachineID: "saved-machine",
	}
	if err := saveTraeAuth(traeAuthPath(credPath), auth); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		device := newTraeDevice(credPath)
		if device.ID != auth.DeviceID || device.MachineID != auth.MachineID {
			t.Fatalf("saved device identity changed: %+v", device)
		}
	}
}

func TestNewTraeDeviceMigratesDesktopIdentity(t *testing.T) {
	dir := t.TempDir()
	desktopPath := filepath.Join(dir, "desktop-storage.json")
	desktop := []byte(`{"telemetry.devDeviceId":"desktop-device","telemetry.machineId":"desktop-machine"}`)
	if err := os.WriteFile(desktopPath, desktop, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAE_STORAGE_FILE", desktopPath)

	credPath := filepath.Join(dir, "account", "trae.storage.json")
	auth := &traeOAuthCred{
		Token: "token", RefreshToken: "refresh", Host: traeAPIHost,
		DeviceID: "desktop-device", MachineID: "desktop-machine",
	}
	if err := saveTraeAuth(traeAuthPath(credPath), auth); err != nil {
		t.Fatal(err)
	}
	migrated := newTraeDevice(credPath)
	if migrated.ID == auth.DeviceID || migrated.MachineID == auth.MachineID {
		t.Fatalf("legacy desktop identity was not migrated: %+v", migrated)
	}

	// A successful login saves the replacement, which later logins must reuse.
	auth.DeviceID, auth.MachineID = migrated.ID, migrated.MachineID
	if err := saveTraeAuth(traeAuthPath(credPath), auth); err != nil {
		t.Fatal(err)
	}
	again := newTraeDevice(credPath)
	if again.ID != migrated.ID || again.MachineID != migrated.MachineID {
		t.Fatalf("migrated identity was not stable: first=%+v second=%+v", migrated, again)
	}
}

func TestTraeDeviceInfo(t *testing.T) {
	d := traeDevice{
		ID:          "dev",
		MachineID:   "machine",
		Name:        "host",
		Model:       "model",
		Brand:       "brand",
		CPU:         "cpu",
		OSInfo:      "linux",
		OSVersion:   "1",
		AppVersion:  "3.4.13",
		PackageType: "TRAE_CN",
	}
	raw, _ := json.Marshal(d.deviceInfo("pub"))
	var info map[string]any
	_ = json.Unmarshal(raw, &info)
	if info["DeviceID"] != "dev" || info["DevicePublicKey"] != "pub" {
		t.Fatalf("unexpected device info: %s", raw)
	}
	if info["PlatformCode"] != "IDE_PC" {
		t.Fatalf("PlatformCode = %v", info["PlatformCode"])
	}
}
