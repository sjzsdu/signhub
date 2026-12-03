# SignHub - Implementation Plan

> 仓库根：`/home/sjz/Codes/signhub`。MVP 目标：豆包 / Trae / MiniMax 三平台跑通「账号接入 → 登录态捕获 → 签到 → 看板」全链路。

## Task 1: 环境搭建与 MyGo 项目骨架
- **Status**: `completed`
- **Priority**: high
- **Depends On**: None
- **Completion Evidence**:
  - Go 1.27.4 安装于 `~/.local/go`，`go version` 输出 `go version go1.27.4 linux/amd64`。
  - Node v22.14.0 + npm 10.9.2 安装于 `~/.local/node`，bun 1.4.5 安装于 `~/.local/node/bin/bun`。
  - `mygo init -template web` 生成骨架（mygo v0.11.1），`go build ./...` 退出码 0。
  - `bun run dev` 启动：Vite ready、`Built signhub Dev`、`signhub-dev` 进程运行；用户目视确认窗口正常显示（960×640，含 Greeter 页面）。
  - WebKitGTK 4.1 系统依赖已满足（`libwebkit2gtk-4.1-0` 已安装）。
  - `rule` TR-1.1 通过。
- **Description**:
  - 安装 Go (>=1.22) 与前端工具链（bun 优先，否则 node）。
  - 用 `go run github.com/egoist/mygo/cmd/mygo@latest init` 初始化 MyGo 项目到 `/home/sjz/Codes/signhub`（web 前端模板，TS + Vite）。
  - 确认 `mygo dev` 能启动并弹出空白窗口，前端热更新正常。
  - 初始化 git 仓库。
- **Acceptance Criteria Addressed**: 基础设施（所有 AC 的前置）
- **Test Requirements**:
  - `rule` TR-1.1: `go version` 输出 >= 1.22；`mygo dev` 启动后窗口可见、前端 `/` 页面渲染无报错。Evidence: 命令输出 + 窗口截图。
- **Notes**: MyGo 用系统 WebView，Linux 需 WebKitGTK；若缺失需安装 `libwebkit2gtk-4.1` 等依赖。

## Task 2: 可行性闸门——验证 MyGo 能从 webview 读取第三方 cookie
- **Status**: `completed`
- **Priority**: high
- **Depends On**: Task 1
- **Completion Evidence**:
  - 探针程序：`mygo.NewSession("probe")` 独立会话，`session.Cookies.Set` 注入 28 个 doubao.com cookie 后打开 `doubao.com/chat/`，轮询 `session.Cookies.List(CookieFilter{Domain:"doubao.com"})`。
  - 日志：`seeded 28 doubao cookies` → `t=2s count=30 names=[... sessionid sessionid_ss ...]` → `PASS: detected sessionid, httpOnly=true`。
  - 结论：MyGo 能读取第三方 httpOnly cookie；且 `Set` 可导入 autosign storage_state，**捕获方案采用 `Session.Cookies`（每账号独立 Session，天然隔离）**，无需降级方案。
  - `rule` TR-2.1、TR-2.2 通过（日志仅打印 cookie 名，未打印任何值）。
- **Description**:
  - 写最小实验：MyGo 窗口 `LoadURL("https://www.doubao.com/chat/")`，Go 侧定时调用 `CookiesModule.List(CookieFilter{Domain:"doubao.com"})` 打印 cookie 名（绝不打印值）。
  - 手动扫码登录豆包，观察是否能捕获到 `sessionid`/`sessionid_ss`（含 httpOnly）。
  - 结论决定后续捕获方案：成功→用 CookiesModule；失败→降级方案（注入 JS / 让 adapter 脚本在 webview 上下文执行），并回 spec 更新 Open Question。
- **Acceptance Criteria Addressed**: AC-1 的技术前提
- **Test Requirements**:
  - `rule` TR-2.1: 登录后 Go 侧捕获到名为 `sessionid` 的 cookie（仅校验 name 存在）。Evidence: 实验日志输出 cookie 名列表。
  - `rule` TR-2.2: 实验日志中不出现任何 cookie 值（仅 name）。Evidence: grep 日志无 `sessionid=` 后值。
- **Notes**: 这是整个项目的可行性闸门。若失败需与用户确认降级方案后再继续。

## Task 3: 数据模型与本地存储层
- **Status**: `pending`
- **Priority**: high
- **Depends On**: Task 1
- **Description**:
  - 定义账号模型：`Account{ID, Name, Platform, CredentialPath, Enabled, CreatedAt}`。
  - 定义签到历史模型：`SigninRecord{AccountID, Platform, Date, Result, Report, Diag, Credits, At}`。
  - 定义 adapter 统一输出 JSON schema（与 autosign 脚本输出对齐：`{result, report, diag, ...}`）。
  - 用 `App.Path(mygo.PathUserData)` 下的 JSON 文件持久化；账号凭据存 `accounts/<id>/`，权限 0600。
- **Acceptance Criteria Addressed**: AC-2（隔离存储）、AC-6（权限）、AC-8（看板数据基础）
- **Test Requirements**:
  - `rule` TR-3.1: 创建账号后 `accounts/<id>/` 目录存在，写入的凭据文件权限为 0600。Evidence: `ls -l`。
  - `rule` TR-3.2: 两个账号的凭据路径不同，删除一个不影响另一个。Evidence: 文件系统检查。

## Task 4: 后端服务骨架与 IPC 绑定
- **Status**: `pending`
- **Priority**: high
- **Depends On**: Task 3
- **Description**:
  - 实现 Go 服务 `AccountService`（List/Get/Create/Delete/Reconnect）与 `SigninService`（Run/History），用 `mygo.Bind` 绑定。
  - 生成 TS 客户端，前端页面能调用 `AccountService.List()` 并渲染（先用假数据打通 IPC 链路）。
- **Acceptance Criteria Addressed**: 所有 UI 交互的前置
- **Test Requirements**:
  - `rule` TR-4.1: 前端调用 `AccountService.List()` 返回数据并在页面渲染。Evidence: 前端控制台 + 页面截图。

## Task 5: 豆包账号接入——webview 登录窗口与 cookie 自动捕获
- **Status**: `pending`
- **Priority**: high
- **Depends On**: Task 2, Task 4
- **Description**:
  - 添加账号时选平台"豆包"，打开独立 webview 窗口 `LoadURL` 豆包登录页。
  - Go 侧轮询 `CookiesModule.List`，检测到 `sessionid` 即序列化全部 doubao.com cookie 为 JSON 存到 `accounts/<id>/doubao.cookies.json`（0600），关窗，账号标记已连接。
  - 捕获前 / 关窗前 BringToFront，给用户明确提示。
  - 捕获的 cookie JSON 兼容 autosign 的 storage_state 格式（或写转换函数），供 Task 9 桥接。
- **Acceptance Criteria Addressed**: AC-1, AC-6, AC-9
- **Test Requirements**:
  - `rule` TR-5.1: 添加账号→登录后 `accounts/<id>/doubao.cookies.json` 存在且含 sessionid。Evidence: 文件 + cookie 名列表。
  - `rule` TR-5.2: 凭据文件权限 0600。Evidence: ls。
  - `rubric` TR-5.3: 接入流程顺畅度；scale 1-5；anchors 1=需手工改文件/多次重试, 3=有引导偶发重试, 5=选平台→登录→自动捕获一次成功；threshold >= 4；Evidence: 走查步骤记录。
- **Notes**: 依赖 Task 2 验证通过；若 Task 2 用降级方案，此处同步调整。

## Task 6: 多账号 cookie 隔离
- **Status**: `pending`
- **Priority**: medium
- **Depends On**: Task 5
- **Description**:
  - 捕获完成后调用 `CookiesModule` Clear 对应域名 cookie，确保下一个账号登录窗口是干净状态。
  - 验证账号 a 与账号 b 的 sessionid 不同且互不覆盖。
- **Acceptance Criteria Addressed**: AC-2
- **Test Requirements**:
  - `rule` TR-6.1: 连续添加两个豆包账号，两文件 sessionid 值不同。Evidence: 对比哈希。
  - `rule` TR-6.2: 删除账号 b 后账号 a 的凭据文件仍在且可用。Evidence: 文件检查。

## Task 7: Trae 账号接入——客户端 token 读取
- **Status**: `pending`
- **Priority**: medium
- **Depends On**: Task 4
- **Description**:
  - 迁移或桥接 autosign `trae_signin.py` 的 `load_auth`/`decrypt_auth` 逻辑：定位 Linux 上 Trae 客户端 token 存储路径并解密。
  - 接入账号时（或检测到本机 Trae 已登录）自动复制 token 到账号目录；提供"刷新 token"入口。
  - 注意：Trae 客户端一次只登一个号，多账号需用户切号后快照（与 autosign 同理），看板要提示。
- **Acceptance Criteria Addressed**: AC-1（Trae 变体）、AC-3 前置
- **Test Requirements**:
  - `rule` TR-7.1: 本机 Trae 已登录时，接入账号能读到有效 token 并存到账号目录。Evidence: token 存在且未过期（不打印值）。
  - `rule` TR-7.2: 日志不打印 token 明文。Evidence: grep。

## Task 8: MiniMax 账号接入——OAuth token 捕获
- **Status**: `pending`
- **Priority**: medium
- **Depends On**: Task 4
- **Description**:
  - 桥接 mcode：触发 `mcode login` 设备码授权，完成后把 `~/.minimax/auth/.../auth.json` 复制到账号目录。
  - 处理"Already signed in"：先 `mcode logout` 再登录；主账号 mcode 登录态需备份，接入后提示用户恢复。
  - 支持 refreshToken 自动续期（桥接 autosign `minimax_signin.py` 的 refresh 逻辑）。
- **Acceptance Criteria Addressed**: AC-1（MiniMax 变体）
- **Test Requirements**:
  - `rule` TR-8.1: 完成设备码授权后账号目录有 auth.json 副本且 accessToken 有效。Evidence: adapter 调用返回非 NO_AUTH。
  - `rule` TR-8.2: 接入流程不破坏主账号 mcode（或有备份可恢复）。Evidence: 主账号 auth.json 备份存在。

## Task 9: 签到适配层——adapter 抽象 + 桥接 autosign（豆包）
- **Status**: `pending`
- **Priority**: high
- **Depends On**: Task 4, Task 5
- **Description**:
  - 定义 Go `Adapter` 接口：`Run(ctx, account) (Result, error)`，Result 对齐统一 JSON schema。
  - 实现 `ScriptAdapter`：subprocess 调用 autosign `.venv` 中的对应脚本，传环境变量（如 `DOUBAO_STATE_FILE` 指向账号凭据文件），解析 stdout JSON。
  - 先接豆包：验证用捕获的 cookie 文件能成功签到或返回"已签"。
- **Acceptance Criteria Addressed**: AC-3（豆包）、AC-4、AC-7
- **Test Requirements**:
  - `rule` TR-9.1: 对已连接豆包账号调用 adapter，返回 result ∈ {OK, ALREADY} 或带 diag 的失败。Evidence: adapter 输出 JSON。
  - `rule` TR-9.2: adapter 输出与日志不含 cookie/token 明文。Evidence: grep。
  - `rule` TR-9.3: 失败时 diag 非空（如登录态过期返回 NO_AUTH）。Evidence: 用过期凭据触发一次。

## Task 10: Trae adapter 接入
- **Status**: `pending`
- **Priority**: medium
- **Depends On**: Task 9, Task 7
- **Description**:
  - 实现 Trae 的 ScriptAdapter（调用 autosign `trae_signin.py`，传环境变量指向账号 token）。
  - 验证签到成功/已签/失败三种结果。
- **Acceptance Criteria Addressed**: AC-3（Trae）、AC-4
- **Test Requirements**:
  - `rule` TR-10.1: 对已连接 Trae 账号调用返回 result ∈ {OK, ALREADY}。Evidence: 输出 JSON。

## Task 11: MiniMax adapter 接入
- **Status**: `pending`
- **Priority**: medium
- **Depends On**: Task 9, Task 8
- **Description**:
  - 实现 MiniMax 的 ScriptAdapter（调用 autosign `minimax_signin.py`，传 `MINIMAX_AUTH_FILE` 环境变量）。
  - 验证含 refresh 续期的签到结果。
- **Acceptance Criteria Addressed**: AC-3（MiniMax）、AC-4
- **Test Requirements**:
  - `rule` TR-11.1: 对已连接 MiniMax 账号调用返回 result ∈ {OK, ALREADY}。Evidence: 输出 JSON。

## Task 12: 定时调度 + 手动签到 + 历史持久化
- **Status**: `pending`
- **Priority**: high
- **Depends On**: Task 9, Task 10, Task 11
- **Description**:
  - 集成 cron（如 `robfig/cron`），按配置的每日时间自动运行所有启用账号的 adapter。
  - 错误隔离：一个账号/平台失败不阻断其余；并发度受控。
  - 每次签到结果写入历史存储；前端可手动触发单个或全部签到。
- **Acceptance Criteria Addressed**: AC-5, AC-3
- **Test Requirements**:
  - `rule` TR-12.1: 触发"运行全部"后，3 个平台各产生一条历史记录；人为让一个失败，其余仍完成。Evidence: 历史记录 + 日志。
  - `rule` TR-12.2: 单账号手动签到返回结果并刷新看板。Evidence: 看板状态变化。

## Task 13: 主看板 UI
- **Status**: `pending`
- **Priority**: high
- **Depends On**: Task 4, Task 12
- **Description**:
  - 前端实现账号×平台表格看板：单元格显示今日状态（✅/⏳/❌）+ 今日积分；失败单元格可展开诊断 + "去续期"按钮。
  - 顶部：账号列表、添加账号按钮、运行全部按钮。
  - 接入真实 IPC 数据。
- **Acceptance Criteria Addressed**: AC-8, AC-10, AC-11
- **Test Requirements**:
  - `rubric` TR-13.1: 看板一眼看清状态；scale 1-5；anchors 1=混乱需多层点击, 3=能看清但布局浪费/需横滚, 5=行列清晰状态色直观失败可一键展开；threshold >= 4；Evidence: 看板截图 + 走查说明。
  - `rule` TR-13.2: 点击失败单元格展示 diag 文本与续期入口。Evidence: 交互截图。

## Task 14: 登录态过期检测与续期提醒
- **Status**: `pending`
- **Priority**: medium
- **Depends On**: Task 12
- **Description**:
  - 依据 token 过期时间（Trae/MiniMax）或签到返回 NO_AUTH（豆包）判断登录态状态。
  - 看板对过期/临期账号标注，续期入口触发 Task 5/7/8 的重新登录流程。
- **Acceptance Criteria Addressed**: AC-12
- **Test Requirements**:
  - `rule` TR-14.1: 用过期凭据签到后，看板该账号标注"需续期"且点击能打开重新登录窗口。Evidence: 看板状态 + 窗口弹出。

## Task 15: 端到端走查与 AC 全覆盖验证
- **Status**: `pending`
- **Priority**: high
- **Depends On**: Task 1–14
- **Description**:
  - 按用户旅程完整走查：添加 3 平台账号（2 套）→ 捕获 → 看板 → 手动签到 → 定时模拟 → 失败诊断 → 续期。
  - 逐条核对 AC-1 至 AC-9，收集证据，修复发现的问题。
- **Acceptance Criteria Addressed**: AC-1 至 AC-9 全部
- **Test Requirements**:
  - `rule` TR-15.1: AC-1～AC-7 每条有对应证据且通过。Evidence: 证据清单。
  - `rubric` TR-15.2: AC-8 看板 >= 4 分、AC-9 接入 >= 4 分。Evidence: 评分记录。
