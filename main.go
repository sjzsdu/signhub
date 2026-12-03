package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
)

func main() {
	mygo.App.SetName("SignHub")
	mygo.App.SetVersion("0.1.0")
	ensureDevIcon()

	store, err := OpenStore()
	if err != nil {
		log.Fatal(err)
	}

	accounts := &AccountService{Store: store}
	signin := &SigninService{Store: store}
	mygo.Bind(accounts, signin)

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "SignHub - 多账号积分资产管家",
			URL:       "/",
			Width:     1120,
			Height:    760,
			MinWidth:  900,
			MinHeight: 560,
		})
		setMainWindow(win)
		startScheduler(store, signin)
		go accounts.refreshAllProfiles()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// ensureDevIcon 补回 mygo dev 在 Linux 上丢失的桌面图标。
// MyGo v0.11.1 构建时会清扫开发目录中不属于资源的文件，
// 把 installDesktopEntry 刚写好的 <exe>.png 删掉，导致
// taskbar 上找不到图标。应用在窗口创建前从旁边的资源复制一份。
func ensureDevIcon() {
	if runtime.GOOS != "linux" || !mygo.IsDev() {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dst := exe + ".png"
	if _, err := os.Stat(dst); err == nil {
		return
	}
	dir := filepath.Dir(exe)
	for _, name := range []string{"icon-dev.png", "icon.png"} {
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		_ = os.WriteFile(dst, src, 0o644)
		return
	}
}
