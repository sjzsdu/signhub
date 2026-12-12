package main

import (
	_ "embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

//go:embed resources/tray.png
var trayIcon []byte

// appTagline 同时用于窗口标题与托盘提示。
const appTagline = "多账号积分资产管家"

// quitting 区分「用户关闭窗口」和「应用正在退出」：前者隐藏到托盘，
// 后者放行窗口关闭。两个回调都在主线程执行，无需加锁。
var quitting bool

func main() {
	mygo.App.SetName("SignHub")
	// 版本不在这里写死：mygo build 会把配置的 version（来自 git tag）注入
	// mygo.packageVersion，App.Version() 自动回落到它。调用 SetVersion 反而会
	// 盖掉注入值，让所有产物都报同一个数字。
	ensureDevIcon()

	store, err := OpenStore()
	if err != nil {
		log.Fatal(err)
	}

	accounts := &AccountService{Store: store}
	contacts := &ContactService{Store: store}
	signin := &SigninService{Store: store}
	mygo.Bind(accounts, contacts, signin, &MetaService{})

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     windowTitle("SignHub", appTagline),
			URL:       "/",
			Width:     1120,
			Height:    760,
			MinWidth:  900,
			MinHeight: 560,
			// 开机自启时直接驻留托盘，不弹出窗口。
			Hidden: mygo.App.WasOpenedAtLogin(),
		})
		setMainWindow(win)

		// 托盘创建失败时保持普通关闭行为，避免窗口藏起来后无法找回。
		if setUpTray(win, signin) {
			win.OnClose(func(e *mygo.CloseEvent) {
				if quitting {
					return
				}
				e.PreventDefault()
				win.Hide()
			})
			// macOS 上点 Dock 图标时把隐藏的窗口带回来。
			mygo.App.OnActivate(func(hasVisibleWindows bool) {
				if !hasVisibleWindows {
					showMainWindow(win)
				}
			})
		}

		startScheduler(store, signin)
		go accounts.refreshAllProfiles()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// setUpTray 创建托盘图标并返回是否成功。菜单提供打开窗口、立即签到、
// 开机自启和退出。
func setUpTray(win *mygo.Window, signin *SigninService) bool {
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "打开主界面", Click: func(*mygo.MenuItem, *mygo.Window) { showMainWindow(win) }},
		{Label: "立即签到", Click: func(*mygo.MenuItem, *mygo.Window) {
			// go f(g()) 会先在当前（主）线程求值 g()。RunAll 里的 WebView
			// 适配器要回到主线程建窗口，主线程被占住就会死锁。
			go func() { notifyTrayResult(signin.RunAll()) }()
		}},
		mygo.Separator(),
		{
			Label:   "开机自启",
			Type:    mygo.MenuItemCheckbox,
			Checked: mygo.App.OpenAtLogin(),
			Click: func(item *mygo.MenuItem, _ *mygo.Window) {
				if err := mygo.App.SetOpenAtLogin(item.Checked); err != nil {
					log.Println("设置开机自启失败:", err)
				}
			},
		},
		mygo.Separator(),
		{Role: mygo.RoleQuit, Label: "退出"},
	})

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "main",
		Icon:    trayIcon,
		ToolTip: windowTitle("SignHub", appTagline),
		Menu:    menu,
	})
	if err != nil {
		log.Println("托盘图标不可用:", err)
		return false
	}

	if runtime.GOOS != "linux" {
		// Linux 的 AppIndicator 只显示菜单；其他平台让主键直接唤起窗口，
		// 右键才弹出菜单。
		tray.SetMenu(nil)
		tray.OnClick(func() { showMainWindow(win) })
		tray.OnRightClick(func() {
			tray.SetMenu(menu)
			defer tray.SetMenu(nil)
			tray.PopUpMenu()
		})
	}

	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
	return true
}

func showMainWindow(win *mygo.Window) {
	win.Show()
	win.Focus()
}

// notifyTrayResult 在窗口隐藏时也能告知托盘触发的签到结果。
func notifyTrayResult(records []SigninRecord) {
	if len(records) == 0 {
		return
	}
	ok := 0
	for _, rec := range records {
		switch strings.ToUpper(rec.Result) {
		case "CLAIMED", "ALREADY", "OK":
			ok++
		}
	}
	_ = mygo.NewNotification(mygo.NotificationOptions{
		Title: "SignHub 签到完成",
		Body:  fmt.Sprintf("成功 %d / 共 %d 个账号", ok, len(records)),
	}).Show()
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
