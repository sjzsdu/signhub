package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// autosignSubdirName 是 autosign 仓库的约定位置：与 SignHub 同级放在家目录下的
// Codes/autosign。真实路径始终优先取 SIGNHUB_AUTOSIGN_DIR，因此换机器、换目录
// 布局都只需要设一个环境变量，不用改代码。
func defaultAutosignDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Codes", "autosign")
}

func autosignDir() string {
	if v := os.Getenv("SIGNHUB_AUTOSIGN_DIR"); strings.TrimSpace(v) != "" {
		return v
	}
	return defaultAutosignDir()
}

func pythonBin() string {
	p := filepath.Join(autosignDir(), ".venv", "bin", "python3")
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return "python3"
}

type adapterSpec struct {
	script  string
	envVar  string
	timeout time.Duration
}

func specFor(platform string) (adapterSpec, error) {
	switch platform {
	case PlatformDoubao:
		return adapterSpec{script: "doubao_signin.py", envVar: "DOUBAO_STATE_FILE", timeout: 4 * time.Minute}, nil
	case PlatformTrae:
		return adapterSpec{script: "trae_signin.py", envVar: "TRAE_STORAGE_FILE", timeout: 90 * time.Second}, nil
	case PlatformMinimax:
		return adapterSpec{script: "minimax_signin.py", envVar: "MINIMAX_AUTH_FILE", timeout: 90 * time.Second}, nil
	case PlatformCodeBuddy:
		return adapterSpec{script: "codebuddy_signin.py", envVar: "CODEBUDDY_AUTH_FILE", timeout: 90 * time.Second}, nil
	case PlatformQwenwork:
		return adapterSpec{script: "qwenwork_signin.py", envVar: "QWENWORK_STATE_FILE", timeout: 90 * time.Second}, nil
	}
	return adapterSpec{}, fmt.Errorf("不支持的平台：%s", platform)
}

// runAdapter bridges the verified autosign Python script for the platform,
// pointing it at this account's credential file and parsing the JSON line
// it prints. Secrets are never logged or returned.
func runAdapter(parent context.Context, acc Account, credentialPath string) AdapterResult {
	spec, err := specFor(acc.Platform)
	if err != nil {
		return AdapterResult{Result: "ERROR", Report: err.Error()}
	}
	if st, err := os.Stat(credentialPath); err != nil || st.IsDir() {
		return AdapterResult{
			Result: "NO_AUTH",
			Report: "该账号还没有登录态，请先连接账号",
			Diag:   map[string]any{"reason": "credential file missing"},
		}
	}
	scriptPath := filepath.Join(autosignDir(), "scripts", spec.script)
	if _, err := os.Stat(scriptPath); err != nil {
		return AdapterResult{
			Result: "ERROR",
			Report: "找不到签到脚本：" + spec.script + missingScriptHint(),
			Diag:   map[string]any{"reason": "adapter script missing", "dir": autosignDir()},
		}
	}

	ctx, cancel := context.WithTimeout(parent, spec.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, pythonBin(), scriptPath, "auto")
	cmd.Dir = filepath.Dir(scriptPath)
	cmd.Env = append(os.Environ(), spec.envVar+"="+credentialPath, "PYTHONIOENCODING=utf-8")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()

	if res, ok := parseAdapterResult(stdout.String()); ok {
		return res
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return AdapterResult{
			Result: "ERROR",
			Report: fmt.Sprintf("签到超时（%s）", spec.timeout),
			Diag:   map[string]any{"timeout": spec.timeout.String()},
		}
	}
	msg := "签到脚本未返回可解析的结果"
	if err != nil {
		msg += "（" + err.Error() + "）"
	}
	if stderr.Len() > 0 {
		msg += "，stderr：" + truncate(stderr.String(), 300)
	}
	return AdapterResult{Result: "ERROR", Report: msg}
}

// missingScriptHint 在脚本找不到时给出可操作的下一步：告诉用户当前查找的目录，
// 以及用 SIGNHUB_AUTOSIGN_DIR 指向自己的 autosign 仓库。
func missingScriptHint() string {
	dir := autosignDir()
	if strings.TrimSpace(dir) == "" {
		return "。请设置环境变量 SIGNHUB_AUTOSIGN_DIR 指向 autosign 仓库根目录"
	}
	return "（查找目录 " + dir + "）。请设置 SIGNHUB_AUTOSIGN_DIR 指向 autosign 仓库根目录"
}

func parseAdapterResult(out string) (AdapterResult, bool) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var res AdapterResult
		if err := json.Unmarshal([]byte(line), &res); err == nil && res.Result != "" {
			return res, true
		}
	}
	return AdapterResult{}, false
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// diagText renders the adapter diag as readable text for the dashboard.
func diagText(res AdapterResult) string {
	if len(res.Diag) == 0 {
		return ""
	}
	data, err := json.MarshalIndent(res.Diag, "", "  ")
	if err != nil {
		return ""
	}
	return truncate(string(data), 4000)
}
