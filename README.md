# SignHub

> 多账号积分资产管家 —— 把散落在各个 AI 平台上的账号签到，收拢成一张看得懂的看板。

[![CI](https://github.com/sjzsdu/signhub/actions/workflows/ci.yml/badge.svg)](https://github.com/sjzsdu/signhub/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/sjzsdu/signhub?label=release)](https://github.com/sjzsdu/signhub/releases)
![Platform](https://img.shields.io/badge/platform-Linux%20%C2%B7%20macOS%20%C2%B7%20Windows-lightgrey)
![Go](https://img.shields.io/badge/Go-pure%20(MyGo)-00ADD8)

SignHub 是一个用 [MyGo](https://github.com/egoist/mygo)（纯 Go + 系统 WebView）编写的桌面应用。它解决的是同时养多个 AI 平台账号时的那套琐碎麻烦：登录态要手工抓、多账号互相覆盖、token 什么时候过期没人告诉、签到到底成没成功只能去翻日志。

核心主张是**零摩擦接入 + 状态可视**：你在应用内置的窗口里像平时一样登录一次，SignHub 自己把登录态捕获到该账号专属目录，之后按时签到、失败给原因、过期前提醒续期。

## 它解决什么问题

如果你用脚本（cron + Playwright 之类）代自己签过日，大概踩过这几个坑：

| 痛点 | 表现 | SignHub 的做法 |
| --- | --- | --- |
| 登录态获取摩擦高 | 扫码后要手工导出 cookie、改配置文件、反复重试 | 应用内开窗登录，Go 侧轮询捕获 cookie / token，落盘即完成 |
| 多账号互相覆盖 | 靠切换快照文件"切号"，一个不小心就把 A 的登录态写进 B | **每个账号一个独立 `mygo.NewSession`**，天然隔离 cookie 与 storage |
| 过期无感知 | 等到签到连续失败才发现登录态死了 | 看板标注续期状态 + 一键续期入口；续期走 `connectFresh`，绝不复用刚失败的那份登录态 |
| 状态不可视 | 结果躺在日志文件里 | 一张表格看板：平台 / 登录态 / 今日状态 / 当前积分 / 本次获得 / 累计获得 |

## 功能

- **账号接入向导**：弹窗选择平台 → 按提示登录 → 自动捕获登录态，全程不需要你去找文件。
- **五种登录机制**统一在一套账号模型下（见下表）。
- **手动与定时签到**：随时点"立即签到"，或设一个每日时间自动跑全部启用账号（默认 09:00）。定时触发按「到点或已过点」判断，应用开得晚了也不会漏签当天。
- **未开放自动重试**：首轮跑完后，对结果为 `INACTIVE / NETWORK / ERROR / PENDING` 的账号每 30 分钟自动重跑，直到成功或 23:30 截止；`NO_AUTH / NO_SESSION` 这类凭据问题不重试，避免无意义地反复打平台。
- **失败可归因**：结果码带中文语义（签到成功 / 今日已签到 / 今日待签到 / 活动未开放 / 登录态失效 / 未连接 / 网络异常 / 签到失败），行内直接显示原因，详情面板展开 adapter 返回的完整诊断 JSON。
- **故障隔离**：单个账号签到失败不会阻断其余账号；`RunAll` 以并发上限 2 跑完全部启用账号，逐个记录结果。
- **常驻托盘**：关闭窗口是隐藏到托盘而不是退出，托盘菜单提供打开主界面、立即签到、开机自启与退出；开机自启启动时直接驻留托盘，不弹窗口。
- **积分口径诚实**：「当前余额」和「本次获得」分列展示，平台真给出总余额才显示余额，否则显示 `—`，不把单次奖励冒充总资产。
- **本软件累计获得**：只统计经由 SignHub 签到成功拿到的积分，单调递增、重启保留，不受历史记录条数上限（500 条）影响。
- **身份展示与脱敏**：账号名优先用平台可解析的身份（昵称 + 脱敏手机号 / 邮箱），落库前脱敏，别名可随时重命名。
- **Linux 桌面图标**：`mygo dev` 与生产构建一致，绕开 MyGo v0.11.1 在 Linux 上清扫开发目录导致图标丢失的问题。

## 支持的平台

| 平台 | 登录态形态 | 接入方式 | 余额来源 |
| --- | --- | --- | --- |
| 豆包 | 网页 cookie（`sessionid`） | 应用内打开豆包网页，扫码登录后自动捕获 | 无公开接口，不显示 |
| Trae | 客户端加密 token | 从本机已登录的 Trae 客户端导入 | 真实总积分 |
| MiniMax | OAuth token | 复用本机 `mcode` 登录态，或发起设备码授权 | 仅 7 天签到面板，不显示 |
| CodeBuddy | 本机插件登录态 | 从本机 CodeBuddy 插件目录导入 | `total_credits` |
| 千问办公 | 网页 storage_state | 拉起浏览器登录，成功后自动保存 | `daily_credits` |

## 架构

```
Frontend   TypeScript + Vite，渲染在系统 WebView 里
           src/main.ts（TS 客户端绑定由 mygo generate 生成）
    |
    |  IPC · mygo.Bind
    v
Go backend
    AccountService   账号 CRUD / 登录态捕获 / 身份刷新
    SigninService    签到执行 / 今日 / 历史
    scheduler.go     每日到点 RunAll + 失败自动重试
    store.go         JSON 落盘，凭据 0600
    profile.go       身份解析与脱敏
    appinfo.go       版本与构建身份（MetaService）
    |
    |  subprocess · 环境变量注入该账号的凭据路径
    v
autosign 仓库   scripts/<platform>_signin.py
                （已验证的签到逻辑：Playwright / 纯 HTTP）
```

**adapter 契约**：Go 侧用对应平台的环境变量（`DOUBAO_STATE_FILE` / `TRAE_STORAGE_FILE` / `MINIMAX_AUTH_FILE` / `CODEBUDDY_AUTH_FILE` / `QWENWORK_STATE_FILE`）指向该账号的登录态文件，执行 `python3 scripts/<platform>_signin.py auto`，取 stdout 最后一行 JSON：

```json
{"result": "CLAIMED", "report": "...", "diag": {"...": "..."}, "credits": 100, "earned": 100}
```

新增平台只需要三件事：在 `models.go` 注册平台与登录提示、在 `adapter.go` 的 `specFor` 里加一条脚本映射、在 `credentials.go` 的 `connect` 里加一个捕获分支。核心调度与看板不用改。

签到执行目前桥接 [autosign](https://github.com/sjzsdu/autosign) 已验证的 Python 脚本（需要 Playwright 的场景走脚本更省事）。这个边界是刻意留的：adapter 契约稳定后，纯 HTTP 的平台可以逐个用 Go 原生重写而不影响上层。

## 目录结构

```
main.go            应用入口：绑定服务、建窗口、起调度、托盘菜单
models.go          平台注册表与 Account / SigninRecord 数据模型
services.go        AccountService 与 SigninService（暴露给前端的 IPC 方法）
appinfo.go         MetaService 与版本身份：tag → 注入 → 界面
credentials.go     五种登录态的捕获、导入与校验
adapter.go         autosign 脚本桥接层与结果解析
profile.go         账号身份解析与手机号 / 邮箱脱敏
scheduler.go       每日定时 + 失败自动重试
store.go           JSON 持久化，凭据按账号目录 0600 落盘
src/               前端（看板渲染、弹窗向导、详情面板）
scripts/           只读身份探针（MiniMax / 千问办公）
.trae/specs/       完整 PRD 与 23 个任务的验收记录
.agents/skills/    MyGo 开发与原生模块维护的 agent 技能文档
```

## 安装与运行

### 依赖

- Go（版本以 `go.mod` 的 `go` 指令为准）
- Bun（或 Node）用于前端构建
- [MyGo](https://github.com/egoist/mygo) CLI —— 由 `package.json` 的 `mygo-cli` 依赖提供，无需单独安装
- **autosign 仓库**及其 `.venv` —— 签到脚本在那边，SignHub 只负责调度与展示

### 首次运行

```bash
git clone https://github.com/sjzsdu/signhub.git
cd signhub
bun install

# 指向你自己的 autosign 仓库（默认找 ~/Codes/autosign）
export SIGNHUB_AUTOSIGN_DIR="$HOME/Codes/autosign"

bun run generate   # 由 Go 方法生成 src/mygo.ts 客户端绑定
bun run dev        # 开发模式：Vite + 热更新 + 系统 WebView
```

如果不想设环境变量，把 autosign 放在 `~/Codes/autosign` 即可命中默认值。找不到脚本时，看板的错误提示会直接把当前查找目录和该环境变量名告诉你。

### 其他命令

```bash
bun run dev:web      # 只起前端（http://localhost:5173），不拉桌面窗口
bun run typecheck    # tsc --noEmit
bun run build        # 生产构建（桌面应用）
bun run dev:ios      # 移动端目标
bun run dev:android
go test ./...        # 单元测试
```

## 版本与发布

版本号的唯一来源是 **git tag**，没有第二处需要手工同步的副本：

- `mygo.config.ts` 加载时执行 `git describe --tags --dirty` 推导版本；
- `mygo build` 把它注入 `mygo.packageVersion`（Go 侧故意**不调用** `SetVersion`，那行会盖掉注入值）；
- `App.Version()` 读回它，用于窗口标题、托盘提示与看板头部副标题，形如 `v0.1.0 (2e6f2d0)`。

在 `v0.1.0` tag 上构建得到 `v0.1.0`；tag 之后的开发构建得到 `0.1.0-3-ge4bdcbd`，工作区未提交时再加 `-dirty`——本地跑起来的二进制因此总能对上某个具体提交。commit 短哈希来自 Go 自带的 `-buildvcs`，不需要构建脚本参与。

推 tag 即触发跨平台发布（linux/amd64、linux/arm64、darwin/universal、windows/amd64），产物挂到 GitHub Release：

```bash
git tag v0.2.0 && git push origin v0.2.0
```

Release 流水线会先断言 `git describe --tags --dirty` 等于触发发布的 tag，不一致就直接失败，避免发出版本号对不上的产物。注意它依赖完整历史（workflow 里已设 `fetch-depth: 0`）——浅克隆拿不到 tag 时版本会退化成兜底字面值。

## 数据与安全

- 账号、签到记录、设置存在用户数据目录：Linux 下生产构建为 `~/.local/share/signhub`，开发构建为 `~/.local/share/signhub-dev`。
- 每个账号的登录态单独放在 `accounts/<账号ID>/` 下，文件权限固定 **0600**、目录 **0700**，账号之间互不读取。
- **凭据不出本机**：签到请求直连平台官方端点，不经过任何第三方服务器；日志与界面输出都不会打印 cookie / token 明文，账号身份落库前按手机号 / 邮箱脱敏。
- 仓库不包含任何真实凭据。集成测试需要真实登录态，默认 **skip**，只有显式设 `SIGNHUB_IT=1` 才会打平台接口：

```bash
SIGNHUB_IT=1 go test ./... -run 'TestAdaptersIntegration|TestRunAllIsolation' -v
```

## 已知限制与路线图

已知限制，如实说明：

- **豆包当前总余额**没有可用接口。签到活动接口的 `progress.total_amount` 是"累计获得额度"而不是剩余额度，容易被误读，因此宁可不显示。
- **MiniMax** 平台只提供 7 天签到面板，没有总积分字段。
- 签到依赖本地进程：窗口可以关到托盘，但托盘也不能关机的时段不会跑；要真正每天不漏，需要打开托盘菜单里的「开机自启」。
- 桌面应用形态，移动端仅保留 `dev:ios` / `dev:android` 骨架，未实装。
- 平台接口一改，adapter 就可能失效。定位是**辅助工具**，不做对抗性绕过开发。

路线图：

- 多平台同账号的矩阵视图（当前 MVP 一个账号绑定一个平台）
- 积分趋势图与月度资产报表
- 纯 HTTP 平台的 Go 原生 adapter，去掉 Python 依赖
- 自动更新的发布通道（MyGo 的 updates 能力尚未启用）
- 可订阅的 adapter 规则，平台变更后不用等发版

## 合规声明

代签到属于**自动化访问平台服务**，可能违反相关平台的服务条款，导致积分回收、功能限制甚至账号封禁。本项目仅供个人学习与研究自己账号的积分状况，使用者需自行评估并接受上述风险。作者不对因使用本项目产生的账号处置后果负责。

请合理使用：不要高频轮询、不要批量注册账号刷取奖励，遵守各平台的服务条款与速率限制。

## 许可

尚未选择许可证。在确定之前，本仓库代码默认保留所有权利（All rights reserved）。
