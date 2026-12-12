package main

// Platform IDs of the adapters SignHub supports.
const (
	PlatformDoubao     = "doubao"
	PlatformTrae       = "trae"
	PlatformMinimax    = "minimax"
	PlatformCodeBuddy  = "codebuddy"
	PlatformModelscope = "modelscope"
	PlatformJimeng     = "jimeng"
	PlatformKling      = "kling"
)

// PlatformInfo describes a platform shown in the "add account" picker.
type PlatformInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// LoginHint tells the user what "connect" does for this platform.
	LoginHint string `json:"loginHint"`
}

// Platforms is the list offered by the frontend.
var Platforms = []PlatformInfo{
	{ID: PlatformDoubao, Name: "豆包", LoginHint: "打开豆包网页，扫码登录后自动捕获登录态"},
	{ID: PlatformTrae, Name: "Trae", LoginHint: "在 SignHub 中打开 Trae 登录页，每个账号独立登录"},
	{ID: PlatformMinimax, Name: "MiniMax", LoginHint: "复用本机 mcode 登录态，或启动设备码授权"},
	{ID: PlatformCodeBuddy, Name: "CodeBuddy", LoginHint: "从本机 CodeBuddy 插件导入登录态"},
	{ID: PlatformModelscope, Name: "魔搭 ModelScope", LoginHint: "打开魔搭网页登录，登录后自动捕获登录态"},
	{ID: PlatformJimeng, Name: "即梦AI", LoginHint: "打开即梦网页登录，登录后自动捕获登录态"},
	{ID: PlatformKling, Name: "可灵AI", LoginHint: "打开可灵网页登录，登录后自动捕获登录态"},
}

// Account is one platform account. Credentials live in
// <userData>/accounts/<ID>/ and are never shared between accounts.
type Account struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Platform       string `json:"platform"`
	Enabled        bool   `json:"enabled"`
	Connected      bool   `json:"connected"`
	NeedsRenewal   bool   `json:"needsRenewal"`
	CredentialFile string `json:"credentialFile"`
	LastError      string `json:"lastError"`
	// ContactID links the account to a locally maintained identity (phone /
	// email) so the user can group accounts and skip re-entering contact data.
	ContactID string `json:"contactId"`
	// DisplayName and Identifier are resolved from the platform credential
	// when the platform exposes them (MiniMax). Name stays the
	// user-editable alias and is the fallback.
	DisplayName string `json:"displayName"`
	Identifier  string `json:"identifier"`
	Balance     int    `json:"balance"`
	HasBalance  bool   `json:"hasBalance"`
	// EarnedCredits is the total awarded by successful sign-ins run through
	// SignHub. It is monotonic and survives history pruning.
	EarnedCredits    int    `json:"earnedCredits"`
	ProfileUpdatedAt string `json:"profileUpdatedAt"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

// Contact is a locally maintained phone/email identity. Accounts reference
// one contact so the same person can span multiple platforms. At least one
// of Phone or Email is required.
type Contact struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Phone     string `json:"phone"`
	Email     string `json:"email"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// SigninRecord is one sign-in attempt for an account.
type SigninRecord struct {
	ID          string `json:"id"`
	AccountID   string `json:"accountId"`
	AccountName string `json:"accountName"`
	Platform    string `json:"platform"`
	Date        string `json:"date"`
	Result      string `json:"result"`
	Report      string `json:"report"`
	Diag        string `json:"diag"`
	Credits     int    `json:"credits"`
	HasCredits  bool   `json:"hasCredits"`
	Balance     int    `json:"balance"`
	HasBalance  bool   `json:"hasBalance"`
	At          string `json:"at"`
	DurationMs  int    `json:"durationMs"`
}

// AdapterResult is the uniform outcome every platform adapter returns:
// {result, report, diag, credits, earned}.
type AdapterResult struct {
	Result  string         `json:"result"`
	Report  string         `json:"report"`
	Diag    map[string]any `json:"diag"`
	Credits *int           `json:"credits"`
	// Balance is the current account balance when the adapter reports it
	// separately from Credits (e.g. ModelScope reports both the award and
	// the remaining balance).
	Balance *int `json:"balance"`
	// Earned is the amount awarded by this run when the adapter reports it
	// separately from Credits (e.g. CodeBuddy's credits is the total).
	Earned *int `json:"earned"`
}

// Settings are the user's persisted preferences.
type Settings struct {
	DailyTime   string `json:"dailyTime"`
	LastRunDate string `json:"lastRunDate"`
}
