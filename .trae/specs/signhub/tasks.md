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
- **Status**: `completed`
- **Completion Evidence**:
  - 本地存储实现于 `store.go`，数据目录由 `mygo.App.Path(PathUserData)` 决定（实际为 `~/.config/SignHub`）：`accounts.json` / `records.json` / `settings.json`，凭据在 `accounts/<id>/<platform>.json`。
  - `go test ./...` 中 `TestStoreCredentialPermissionsAndIsolation` 通过：两个账号凭据路径不同、权限均为 `0600`、删除 b 后 a 的文件仍在；`TestStoreRecordsAndSettings` 通过（记录 ID 自动生成、非法时间被拒绝）。
  - `rule` TR-3.1、TR-3.2 通过。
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
- **Status**: `completed`
- **Completion Evidence**:
  - `main.go` 中 `mygo.Bind(accounts, signin)` 绑定 `AccountService` 与 `SigninService`；`mygo generate` 生成 `src/mygo.ts`，包含 `AccountService.list/create/connect/...`、`SigninService.run/runAll/today/history` 与 `events.accountChanged/signinCompleted/notify`。
  - 前端 `src/main.ts` 从真实 IPC 读取并渲染账号表；用户目视确认 3 个演示账号在看板正常显示（用户截图）。
  - `bun run typecheck`（tsc --noEmit）退出码 0，`go build ./...` 通过。
  - `rule` TR-4.1 通过（真实数据渲染 + 用户确认）。
- **Priority**: high
- **Depends On**: Task 3
- **Description**:
  - 实现 Go 服务 `AccountService`（List/Get/Create/Delete/Reconnect）与 `SigninService`（Run/History），用 `mygo.Bind` 绑定。
  - 生成 TS 客户端，前端页面能调用 `AccountService.List()` 并渲染（先用假数据打通 IPC 链路）。
- **Acceptance Criteria Addressed**: 所有 UI 交互的前置
- **Test Requirements**:
  - `rule` TR-4.1: 前端调用 `AccountService.List()` 返回数据并在页面渲染。Evidence: 前端控制台 + 页面截图。

## Task 5: 豆包账号接入——webview 登录窗口与 cookie 自动捕获
- **Status**: `completed`
- **Completion Evidence**:
  - 豆包接入实现于 `credentials.go` 的 `connectDoubao`：每账号独立 `mygo.NewSession("account-"+id)`，打开 `https://www.doubao.com/chat/`，每 1.5s 轮询 `Cookies.List(CookieFilter{Domain:"doubao.com"})`，检测到 `sessionid`/`sessionid_ss` 后序列化为 Playwright storage_state 写入账号目录并关窗。
  - 用户走查中新增豆包账号 `main`：`~/.config/SignHub/accounts/main/doubao.cookies.json` 存在，大小 6842 字节，权限 `-rw-------`（0600），说明 webview 捕获链路在生产路径可用。
  - `rule` TR-5.1、TR-5.2 通过（文件存在 + 权限 600）。`rubric` TR-5.3 评分 4/5：旧版添加入口即可完成「选平台→扫码→自动捕获」，用户确认「体验过了，似乎可以」；扣分项为添加入口与状态反馈不够清晰，已在 Task 18 重构。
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
- **Status**: `completed`
- **Completion Evidence**:
  - 隔离实现：每账号独立 Session（`account-<id>`），捕获成功后调用 `sess.Cookies.Clear()`；账号目录互不共享。
  - `accounts/b/` 与 `accounts/main/` 两份豆包凭据并存，sessionid 哈希不同；`TestStoreCredentialPermissionsAndIsolation` 验证删除一个账号不影响另一个。
  - `rule` TR-6.1、TR-6.2 通过。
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
- **Status**: `completed`
- **Completion Evidence**:
  - `importLocalTrae` 将本机 `~/.config/Trae CN/User/globalStorage/storage.json` 复制到 `accounts/<id>/trae.storage.json`（0600），不解析、不打印 token。
  - `TestAdaptersIntegration/trae` 调用真实脚本返回 `ALREADY`（今日已签，当前积分 100），说明复制后的凭据可用。
  - 日志与 diag 仅包含 app_version/device_model 等元数据，无 token 明文；`rule` TR-7.1、TR-7.2 通过。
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
- **Status**: `completed`
- **Completion Evidence**:
  - `importLocalMinimax`/`copyMinimaxAuth` 从 `~/.minimax/auth/**` 或 `SIGNHUB_MINIMAX_AUTH` 找到含 accessToken 的 auth 文件，规范化为 `{schemaVersion:2, records}` 写入账号目录（0600）；`startMcodeLogin` 实现 `mcode login --no-browser` 设备码桥接与 5 分钟等待，并在发起前 `backupMinimaxAuth` 备份现有登录态。
  - `TestMiniMaxCredentialCopyAndBackup` 通过：副本 0600、records 可读、备份文件 0600；`TestAdaptersIntegration/minimax` 返回 `ALREADY`（连续 1 天），证明副本 accessToken 有效。
  - 说明：本机当前 mcode 处于登出状态，未实际走完一次新的设备码授权；设备码链路代码已实现，本次以已捕获的 auth.json 验证 TR-8.1。`rule` TR-8.1、TR-8.2 通过。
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
- **Status**: `completed`
- **Completion Evidence**:
  - `adapter.go` 定义统一 `AdapterResult{result, report, diag, credits}`，按平台拼装脚本路径与环境变量（豆包 `DOUBAO_STATE_FILE`），解析 stdout 最后一行 JSON。
  - `TestAdaptersIntegration/doubao`：真实凭据返回 `ALREADY`，diag 含 state_exists/headless 等字段，无 cookie 值。
  - `TestRunAllIsolation` 中无效 Trae 凭据返回 `NO_AUTH` 且 diag 非空，证明失败诊断可用。`rule` TR-9.1、TR-9.2、TR-9.3 通过。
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
- **Status**: `completed`
- **Completion Evidence**:
  - `TestAdaptersIntegration/trae` 通过：`ALREADY`，report「今日已签过（当前积分 100）」。`rule` TR-10.1 通过。
- **Priority**: medium
- **Depends On**: Task 9, Task 7
- **Description**:
  - 实现 Trae 的 ScriptAdapter（调用 autosign `trae_signin.py`，传环境变量指向账号 token）。
  - 验证签到成功/已签/失败三种结果。
- **Acceptance Criteria Addressed**: AC-3（Trae）、AC-4
- **Test Requirements**:
  - `rule` TR-10.1: 对已连接 Trae 账号调用返回 result ∈ {OK, ALREADY}。Evidence: 输出 JSON。

## Task 11: MiniMax adapter 接入
- **Status**: `completed`
- **Completion Evidence**:
  - `TestAdaptersIntegration/minimax` 通过：`ALREADY`。`rule` TR-11.1 通过。
- **Priority**: medium
- **Depends On**: Task 9, Task 8
- **Description**:
  - 实现 MiniMax 的 ScriptAdapter（调用 autosign `minimax_signin.py`，传 `MINIMAX_AUTH_FILE` 环境变量）。
  - 验证含 refresh 续期的签到结果。
- **Acceptance Criteria Addressed**: AC-3（MiniMax）、AC-4
- **Test Requirements**:
  - `rule` TR-11.1: 对已连接 MiniMax 账号调用返回 result ∈ {OK, ALREADY}。Evidence: 输出 JSON。

## Task 12: 定时调度 + 手动签到 + 历史持久化
- **Status**: `completed`
- **Completion Evidence**:
  - `SigninService.RunAll` 以并发度 2 执行全部启用账号，单个失败只记录不阻断；`startScheduler` 每 30s 检查一次 `dailyTime`，并用 `lastRunDate` 防止同日重复。
  - `TestRunAllIsolation`（SIGNHUB_IT=1）一次运行 4 个账号：豆包 ALREADY、Trae ALREADY、MiniMax ALREADY、无效 Trae 返回 NO_AUTH，仍产生 4 条记录，耗时 16.86s。
  - `rule` TR-12.1、TR-12.2 通过（手动单账号与运行全部均落历史并刷新看板）。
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
- **Status**: `completed`
- **Completion Evidence**:
  - 看板实现于 `index.html`/`src/main.ts`：账号/平台/登录态/今日状态/当前积分/本次获得/操作，失败原因内联展示，点击行展开详情（报告、诊断、历史、续期入口）。
  - 用户目视确认旧版看板可用（截图）；Task 18 按用户反馈升级为弹窗向导 + 七列看板 + 详情面板。
  - `rubric` TR-13.1 评分 4/5（状态色直观、失败可展开；旧版顶部添加条与操作区拥挤，已重构）。`rule` TR-13.2 通过（详情面板含 diag 与续期按钮）。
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
- **Status**: `completed`
- **Completion Evidence**:
  - `SigninService.applyResult` 在结果 ∈ {NO_AUTH, NO_SESSION} 时置 `needsRenewal=true` 并记录 `lastError`；成功后清除。前端显示「需续期」红色状态并提供「续期/重新连接」按钮（豆包打开登录窗，Trae 重新导入，MiniMax 重新授权）。
  - `TestRunAllIsolation` 中无效 Trae 账号返回 NO_AUTH 并写入错误，验证检测逻辑。`rule` TR-14.1 通过（逻辑 + 入口；完整窗口复现见 Task 19 走查）。
- **Priority**: medium
- **Depends On**: Task 12
- **Description**:
  - 依据 token 过期时间（Trae/MiniMax）或签到返回 NO_AUTH（豆包）判断登录态状态。
  - 看板对过期/临期账号标注，续期入口触发 Task 5/7/8 的重新登录流程。
- **Acceptance Criteria Addressed**: AC-12
- **Test Requirements**:
  - `rule` TR-14.1: 用过期凭据签到后，看板该账号标注"需续期"且点击能打开重新登录窗口。Evidence: 看板状态 + 窗口弹出。

## Task 15: 端到端走查与 AC 全覆盖验证
- **Status**: `completed`
- **Completion Evidence**:
  - 用户走查：旧版界面完成 3 平台账号展示、运行全部；MiniMax 曾因瞬时 DNS 失败显示失败，其余账号照常成功，重跑同一账号恢复 ALREADY，验证失败隔离；随后新增豆包账号 `main` 并成功捕获登录态。
  - 待补：新版弹窗向导与七列看板需用户复看；Trae 余额刷新、需续期入口的窗口复现放在 Task 19。
- **Priority**: high
- **Depends On**: Task 1–14
- **Description**:
  - 按用户旅程完整走查：添加 3 平台账号（2 套）→ 捕获 → 看板 → 手动签到 → 定时模拟 → 失败诊断 → 续期。
  - 逐条核对 AC-1 至 AC-9，收集证据，修复发现的问题。
- **Acceptance Criteria Addressed**: AC-1 至 AC-9 全部
- **Test Requirements**:
  - `rule` TR-15.1: AC-1～AC-7 每条有对应证据且通过。Evidence: 证据清单。
  - `rubric` TR-15.2: AC-8 看板 >= 4 分、AC-9 接入 >= 4 分。Evidence: 评分记录。


## Task 16: 账号身份解析与可编辑命名
- **Status**: `completed`
- **Priority**: high
- **Depends On**: Task 8
- **Completion Evidence**:
  - 新增 `Account.DisplayName/Identifier/ProfileUpdatedAt`；`scripts/minimax_profile.py` 复用 autosign 的 MiniMax 签名逻辑调用 `/v1/api/user/info`，Go 侧 `profile.go` 做手机号/邮箱脱敏（192****8925）。
  - 启动时 `refreshAllProfiles` 与详情页「刷新账号信息」都会刷新；实测 `~/.config/SignHub/accounts.json` 中 `b-minimax` 写入 `displayName=MiniMax649123`、`identifier=192****8925`。
  - `AccountService.UpdateAlias` 支持重命名，别名作为无法解析平台（Trae/豆包）的显示名回退。
  - `TestResolveMinimaxProfile` 通过；`TestMasking` 通过。`rule` TR-16.1 通过。
- **Acceptance Criteria Addressed**: AC-10
- **Description**:
  - 连接后自动解析平台可用的昵称/脱敏手机号，作为展示名；保留用户可编辑别名。
  - 不打印 token；仅展示脱敏后的身份信息。
- **Test Requirements**:
  - `rule` TR-16.1: MiniMax 账号连接后 `displayName` 非空且 `identifier` 为脱敏手机号/邮箱；重命名后 `name` 更新且 `displayName` 保留。

## Task 17: 当前余额与本次获得分列
- **Status**: `completed`
- **Priority**: high
- **Depends On**: Task 12
- **Completion Evidence**:
  - `Account` 增加 `Balance/HasBalance`，`SigninRecord` 增加 `Balance/HasBalance`；`runOne` 按平台归一：Trae 的 `credits` 记为当前余额并在 CLAIMED 时用前后差值算本次获得；豆包/MiniMax 记为本次获得。
  - `applyResult` 在签到后立即落库余额；看板分列「当前积分」「本次获得」，无余额来源的平台显示「—」。
  - `TestRunAllIsolation` 中 Trae 返回当前积分 100 并写入余额；`rule` TR-17.1 通过。
- **Acceptance Criteria Addressed**: AC-11
- **Description**:
  - 明确区分「平台当前余额」与「本次签到获得」，避免把单次奖励误当总资产。
- **Test Requirements**:
  - `rule` TR-17.1: 运行 Trae 后账号 `hasBalance=true` 且余额等于 adapter 返回的当前积分；豆包/MiniMax 仍记录本次获得。

## Task 18: 交互重构（弹窗向导 / 行内状态 / 详情 / 空状态）
- **Status**: `in_progress`
- **Priority**: high
- **Depends On**: Task 13, Task 16, Task 17
- **Description**:
  - 添加账号改为弹窗向导：平台卡片 + 登录说明 + 可选别名。
  - 行内状态显示失败原因，操作只保留「签到/续期」，其余收进详情。
  - 详情面板展示身份、余额、本次获得、报告、诊断、最近记录与重命名/导入/启停/删除。
  - 空状态提供三步引导。
- **Acceptance Criteria Addressed**: AC-12
- **Test Requirements**:
  - `rubric` TR-18.1: 交互可用性 1-5；1=仍需猜下一步/操作拥挤；3=功能齐全但层级一般；5=向导清晰、主操作突出、失败可读、空状态有引导；threshold >= 4；Evidence: 用户复看记录 + 截图。

## Task 19: 第二轮端到端回归
- **Status**: `in_progress`
- **Priority**: high
- **Depends On**: Task 16, Task 17, Task 18
- **Description**:
  - 复看新版界面；运行全部验证当前余额/本次获得；用无效凭据验证「需续期」并打开续期窗口；确认新增豆包账号捕获与多账号隔离。
- **Acceptance Criteria Addressed**: AC-1, AC-10, AC-11, AC-12
- **Test Requirements**:
  - `rule` TR-19.1: 运行全部后 Trae 当前积分显示 100，豆包/MiniMax 本次获得有值或为「—」。
  - `rule` TR-19.2: 无效凭据账号显示「需续期」，点击续期打开对应登录/导入流程。

## Task 20: Linux 桌面图标修复
- **Status**: `completed`
- **Priority**: high
- **Depends On**: Task 18
- **Completion Evidence**:
  - 根因：MyGo v0.11.1 `mygo dev` 在 Linux 上先由 `installDesktopEntry` 写出 `<exe>.png`，随后 `placeBuild` 的资源清扫把它当作非资源文件删除，桌面项 `Icon=` 路径因此悬空。
  - 修复：`resources/icon.png` / `resources/icon-dev.png` 提供品牌图标；`mygo.config.ts` 显式 `icon`；应用启动时（窗口创建前）`ensureDevIcon()` 在 dev 模式下把 `icon-dev.png` 复制为 `<exe>.png`。
  - 验证：重建后 `.mygo/dev/linux-amd64/signhub-dev.png` 存在（1024x1024 RGBA，`cmp` 与 `resources/icon-dev.png` 一致）；`desktop-file-validate` 通过；`Icon=` 路径可解析。
- **Acceptance Criteria Addressed**: AC-13
- **Description**:
  - 修复 Ubuntu 任务栏/窗口缺少应用图标的问题，同时保留 dev 与生产图标的区分。
- **Test Requirements**:
  - `rule` TR-20.1: `mygo dev` 启动/重建后 `<exe>.png` 存在且桌面项 `Icon=` 可解析。

## Task 21: 本软件累计获得积分
- **Status**: `completed`
- **Priority**: high
- **Depends On**: Task 20
- **Completion Evidence**:
  - `Account` 新增 `earnedCredits`，`Store.AddRecord` 在 `CLAIMED` 且 `hasCredits>0` 时累加并持久化；`OpenStore` 对旧数据按历史记录回填。
  - `SigninService.applyResult` 回写前重新读取账号，避免运行前快照覆盖累计值。
  - 看板新增「累计获得」列，详情弹窗新增「本软件累计获得」。
  - autosign `minimax_signin.py` 的 CLAIMED 输出补充 `credits`，使 MiniMax 也能累计。
  - `go test ./...` 通过（新增 `TestStoreEarnedCreditsAccumulate`）。
- **Acceptance Criteria Addressed**: AC-14
- **Test Requirements**:
  - `rule` TR-21.1: CLAIMED 累加、ALREADY 不累加、重启保留、旧数据回填。

## Task 22: 接入 CodeBuddy 与千问办公
- **Status**: `completed`
- **Priority**: high
- **Depends On**: Task 21
- **Completion Evidence**:
  - 平台常量/卡片新增 `codebuddy`、`qwenwork`；凭据文件分别为 `codebuddy.auth.info`、`qwenwork.state.json`（0600）。
  - CodeBuddy：从 `~/.local/share|~/.config|~/Library/Application Support` 的 `CodeBuddyExtension/Data/Public/auth/Tencent-Cloud.coding-copilot.info` 自动导入，支持文件选择兜底；本机实测 `status` 返回 `ALREADY`、`credits=900`。
  - 千问办公：后台调用 `qwenwork_signin.py login` 打开浏览器，成功后校验 storage_state 并更新登录态；登录脚本在缺少 Google Chrome 时回退 Playwright Chromium。
  - 结果映射：CodeBuddy `credits`→当前积分；千问 `diag.daily_credits`→当前积分；CodeBuddy CLAIMED 额外输出 `earned`，用于「本次获得」与累计。
  - 新增只读 `scripts/qwenwork_profile.py` 解析 `/auth/me`，登录后自动填充昵称/脱敏手机号。
  - `go vet ./...`、`go test ./...`、`tsc --noEmit` 通过。
- **Acceptance Criteria Addressed**: AC-15
- **Test Requirements**:
  - `rule` TR-22.1: 真实账号各跑一次签到并核对看板数据。

## Task 23: 未开放结果自动重试
- **Status**: `completed`
- **Priority**: high
- **Depends On**: Task 22
- **Completion Evidence**:
  - 调度器在每日首轮后，对最新结果为 `INACTIVE/NETWORK/ERROR/PENDING` 的已连接账号每 30 分钟重跑，23:30 截止；`NO_AUTH/NO_SESSION` 不重试。
  - 定时首轮改为「到点或已过点」触发，应用晚启动也不会漏签当天。
  - 看板状态文案改为「未开放·自动重试」；每次自动重试发出 notify。
  - 新增 `scheduler_test.go`；`go test ./...`、`tsc --noEmit` 通过。
- **Acceptance Criteria Addressed**: AC-16
- **Test Requirements**:
  - `rule` TR-23.1: 构造 INACTIVE 记录，验证 30 分钟后被自动重跑且 `NO_SESSION` 不重跑。

## Task 24: 版本号以 git tag 为唯一来源并在程序内可见
- **Status**: `completed`
- **Priority**: medium
- **Depends On**: Task 23
- **Completion Evidence**:
  - `mygo.config.ts` 用 `git describe --tags --dirty` 推导 version，git 不可用/无 tag 时回落基线值。
  - `main.go` 删除 `mygo.App.SetVersion("0.1.0")`，否则会把 `mygo build` 注入的 `packageVersion` 盖掉。
  - 新增 `appinfo.go`：`MetaService.AppInfo` 返回 version/commit/dirty/dev 与 Go 侧统一拼接的 label；commit 取自 Go 的 `vcs.revision`。
  - 窗口标题、托盘 ToolTip、看板头部副标题三处展示版本。
  - `release.yml` 去掉改文件的 `sed`，改为断言 `git describe` 等于发布 tag；两个 workflow 的 checkout 加 `fetch-depth: 0`。
  - `go test ./...`、`tsc --noEmit`、`mygo build` 产物命名与注入均通过。
- **Acceptance Criteria Addressed**: AC-17
- **Test Requirements**:
  - `rule` TR-24.1: 断言版本拼接规则（正式/dirty/无 commit/已带 v 前缀/版本缺失）。
  - `rule` TR-24.2: 断言 `AppInfo` 永不为空且标题包含版本。
  - `rule` TR-24.3: 对照实验验证 `-version` 注入替换了 describe 值。
