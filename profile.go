package main

import (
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

type minimaxProfile struct {
	Name   string `json:"name"`
	Phone  string `json:"phone"`
	Email  string `json:"email"`
	UserID string `json:"userId"`
	Error  string `json:"error"`
}

// resolveMinimaxProfile asks the MiniMax user-info API for the account's
// nickname and contact info. Only presentation data is returned; tokens
// never leave the helper script.
func resolveMinimaxProfile(credentialPath string) (minimaxProfile, error) {
	if st, err := os.Stat(credentialPath); err != nil || st.IsDir() {
		return minimaxProfile{}, errors.New("登录态文件不存在")
	}
	script := filepath.Join("scripts", "minimax_profile.py")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, pythonBin(), script)
	cmd.Env = append(os.Environ(),
		"MINIMAX_AUTH_FILE="+credentialPath,
		"SIGNHUB_AUTOSIGN_DIR="+autosignDir(),
	)
	out, err := cmd.Output()
	if err != nil {
		return minimaxProfile{}, fmt.Errorf("读取 MiniMax 账号信息失败：%w", err)
	}
	var p minimaxProfile
	line := strings.TrimSpace(string(out))
	if idx := strings.LastIndex(line, "\n"); idx >= 0 {
		line = line[idx+1:]
	}
	if err := json.Unmarshal([]byte(line), &p); err != nil {
		return minimaxProfile{}, errors.New("账号信息返回格式异常")
	}
	if p.Error != "" {
		return minimaxProfile{}, errors.New(p.Error)
	}
	return p, nil
}

// refreshProfile fills DisplayName/Identifier from the platform credential
// when the platform exposes them. Failures are silent: the alias remains.
func (a *AccountService) refreshProfile(id string) (Account, error) {
	acc, ok := a.Store.Get(id)
	if !ok {
		return Account{}, errors.New("账号不存在")
	}
	if acc.Platform != PlatformMinimax {
		return acc, nil
	}
	p, err := resolveMinimaxProfile(a.Store.CredentialPath(acc))
	if err != nil {
		return acc, err
	}
	acc.DisplayName = displayNameFromProfile(p, acc.Name)
	acc.Identifier = identifierFromProfile(p)
	acc.ProfileUpdatedAt = time.Now().Format(time.RFC3339)
	acc, err = a.Store.Update(acc)
	if err == nil {
		emitAccount(acc)
	}
	return acc, err
}

// refreshAllProfiles refreshes resolvable profiles after startup so names
// stay current without blocking the window.
func (a *AccountService) refreshAllProfiles() {
	for _, acc := range a.Store.Accounts() {
		if acc.Platform == PlatformMinimax && acc.Connected {
			_, _ = a.refreshProfile(acc.ID)
		}
	}
}

func displayNameFromProfile(p minimaxProfile, fallback string) string {
	if strings.TrimSpace(p.Name) != "" {
		return strings.TrimSpace(p.Name)
	}
	if masked := maskPhone(p.Phone); masked != "" {
		return masked
	}
	return fallback
}

func identifierFromProfile(p minimaxProfile) string {
	if masked := maskPhone(p.Phone); masked != "" {
		return masked
	}
	return maskEmail(p.Email)
}

func maskPhone(phone string) string {
	phone = strings.TrimSpace(phone)
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
	if len(digits) < 7 {
		return ""
	}
	return digits[:3] + "****" + digits[len(digits)-4:]
}

func maskEmail(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		return ""
	}
	local, domain := email[:at], email[at+1:]
	if len(local) <= 2 {
		return "**@" + domain
	}
	return local[:2] + "***@" + domain
}

// accountLabel is what the user sees for an account: the resolved platform
// name when available, otherwise the alias.
func accountLabel(acc Account) string {
	if strings.TrimSpace(acc.DisplayName) != "" {
		return acc.DisplayName
	}
	return acc.Name
}
