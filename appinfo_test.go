package main

import (
	"strings"
	"testing"
)

func TestFormatVersion(t *testing.T) {
	cases := []struct {
		name string
		info AppInfo
		want string
	}{
		{
			name: "tag 上的正式版",
			info: AppInfo{Version: "0.1.0", Commit: "e4bdcbd"},
			want: "v0.1.0 (e4bdcbd)",
		},
		{
			name: "工作区有未提交改动",
			info: AppInfo{Version: "0.1.0", Commit: "e4bdcbd", Dirty: true},
			want: "v0.1.0 (e4bdcbd, dirty)",
		},
		{
			name: "源码包构建拿不到 commit",
			info: AppInfo{Version: "0.1.0"},
			want: "v0.1.0",
		},
		{
			name: "describe 已带 v 前缀时不重复",
			info: AppInfo{Version: "v0.2.0-3-ge4bdcbd"},
			want: "v0.2.0-3-ge4bdcbd",
		},
		{
			name: "版本缺失时留空而不是写出 v",
			info: AppInfo{Commit: "e4bdcbd"},
			want: "",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if got := formatVersion(tc.info); got != tc.want {
				t.Fatalf("formatVersion() = %q, 期望 %q", got, tc.want)
			}
		})
	}
}

// TestBuildRevisionShape 只约束格式：commit 是否可用取决于构建方式
// （源码包、go test 的构建缓存都可能没有），因此不能断言它非空。
func TestBuildRevisionShape(t *testing.T) {
	rev := buildRevision()
	if rev == "" {
		return
	}
	if len(rev) != 7 {
		t.Fatalf("vcs.revision 应截成 7 位，实际 %q", rev)
	}
	if strings.ContainsAny(rev, " \t") {
		t.Fatalf("commit 里不应有空白：%q", rev)
	}
}

// TestAppInfoNeverEmpty 保证无论 git 与注入是否可用，界面都不会出现空版本号。
func TestAppInfoNeverEmpty(t *testing.T) {
	info := appInfo()
	if strings.TrimSpace(info.Version) == "" {
		t.Fatal("Version 为空：回落到 baselineVersion 的分支失效了")
	}
	if info.Label != formatVersion(info) {
		t.Fatalf("Label 与拼接规则不一致：%q vs %q", info.Label, formatVersion(info))
	}
	label := info.Label
	if label == "" || !strings.HasPrefix(label, "v") {
		t.Fatalf("versionLabel 应始终以 v 开头，实际 %q", label)
	}
	title := windowTitle("SignHub", appTagline)
	if !strings.HasPrefix(title, "SignHub "+label+" - ") {
		t.Fatalf("窗口标题应带上版本，实际 %q", title)
	}
	if !strings.HasSuffix(title, appTagline) {
		t.Fatalf("窗口标题丢掉了副标题，实际 %q", title)
	}
}
