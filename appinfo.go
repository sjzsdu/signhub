package main

import (
	"runtime/debug"
	"strings"

	"github.com/egoist/mygo"
)

// AppInfo 是给界面与诊断用的应用身份信息。
type AppInfo struct {
	// Version 来自发布 tag：mygo build 会把配置的 version 注入
	// mygo.packageVersion，App.Version 再回落到它。
	Version string `json:"version"`
	// Commit 是 Go 自己在构建时记录的 vcs.revision 前 7 位，
	// 不依赖任何构建脚本；从源码包构建时为空。
	Commit string `json:"commit"`
	// Dirty 表示构建时工作区有未提交改动。
	Dirty bool `json:"dirty"`
	// Dev 区分 mygo dev 与打包产物。
	Dev bool `json:"dev"`
	// Label 是拼接好的展示形式，由 Go 侧统一生成，避免前端再实现一遍
	// 同样的拼接规则而导致两处漂移。
	Label string `json:"label"`
}

// MetaService 暴露应用身份信息，供看板头部展示。
type MetaService struct{}

// AppInfo returns the running build's version and revision.
func (m *MetaService) AppInfo() AppInfo {
	return appInfo()
}

// baselineVersion 只在 git 不可用（源码包构建）或仓库还没有 tag 时兜底，
// 正常发布的版本号始终来自 tag。
const baselineVersion = "0.1.0"

// appInfo 报告这次构建的身份。版本刻意不调用 SetVersion 写死：那行会盖掉
// mygo build 注入的 packageVersion，让所有产物都报同一个数字。
func appInfo() AppInfo {
	info := AppInfo{
		Version: strings.TrimSpace(mygo.App.Version()),
		Commit:  buildRevision(),
		Dirty:   buildModified(),
		Dev:     mygo.IsDev(),
	}
	if info.Version == "" {
		info.Version = baselineVersion
	}
	info.Label = formatVersion(info)
	return info
}

// versionLabel 是给窗口标题和头部用的可读形式，例如
// "v0.1.0 (e4bdcbd, dirty)"。信息不足时逐段省略。
func versionLabel() string {
	return formatVersion(appInfo())
}

// formatVersion 单独拆开，便于对拼接规则做断言。
func formatVersion(info AppInfo) string {
	if info.Version == "" {
		return ""
	}
	label := "v" + strings.TrimPrefix(info.Version, "v")
	if info.Commit == "" {
		return label
	}
	if info.Dirty {
		return label + " (" + info.Commit + ", dirty)"
	}
	return label + " (" + info.Commit + ")"
}

// windowTitle 把版本并入标题，供窗口标题与托盘提示共用；版本拿不到时
// 退回不带版本的写法，避免出现 "SignHub  - xxx" 这种空洞。
func windowTitle(name, tagline string) string {
	if label := versionLabel(); label != "" {
		return name + " " + label + " - " + tagline
	}
	return name + " - " + tagline
}

func buildSetting(key string) string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range bi.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}

func buildRevision() string {
	rev := buildSetting("vcs.revision")
	if len(rev) < 7 {
		return ""
	}
	return rev[:7]
}

func buildModified() bool {
	return buildSetting("vcs.modified") == "true"
}
