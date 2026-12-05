# SignHub（多账号积分资产管家）- Product Requirements Document

> 工作名 `signhub`，仓库根目录 `/home/sjz/Codes/signhub`。名称可在 Approve 阶段调整。

## Overview
- **Summary**：一个 MyGo（纯 Go）桌面应用，集中管理多个 AI 平台的多个账号——可视化登录、自动捕获登录态、定时/手动签到、统一看板展示签到状态与积分资产，并在登录态过期前主动提醒续期。
- **Purpose**：解决"散落在多个平台的多套账号签到难维护、状态不可视、登录态易过期且互相覆盖"的痛点（用户当前在 autosign 脚本上正经历这些问题）。
- **Target Users**：在多个 AI 平台（豆包、Trae、MiniMax、千问等）拥有多套账号、靠签到累积积分/额度的个人用户；技术背景，能接受本地运行桌面应用。

## Goals
- 让账号接入零摩擦：用户在应用内置窗口里**像平时一样登录**，应用自动捕获登录态，无需扫码后手工排错。
- 让签到状态可视：一张看板看清今天每个账号、每个平台签了没、失败原因。
- 多账号一等公民：账号之间登录态完全隔离，互不覆盖。
- 变"失效救火"为"到期预防"：登录态过期前提醒，一键续期。
- MVP 跑通三种登录机制各一个平台：浏览器 cookie（豆包）、客户端 token（Trae）、OAuth（MiniMax）。第二轮扩展了本地插件登录态（CodeBuddy）与网页登录（千问办公）。

## Non-Goals
- 不做云端托管 / SaaS（账号凭据只存本地）。
- MVP 不做积分趋势图、月度资产报表（先展示当前状态，报表列为后续）。
- MVP 不做社区共享适配规则（先内置 5 个平台 adapter，规则订阅列为后续）。
- 不做代签到绕过机制的对抗性开发；定位为"辅助工具"，接受平台变更可能导致适配失效。
- 不迁移 autosign 仓库；autosign 继续独立存在，其已验证的签到逻辑作为 MVP adapter 的桥接来源。

## Background & Context
- 用户已有 `autosign` 项目（Python + Playwright + cron），在 `/home/sjz/Codes/autosign`，已支持 8 个平台签到，但存在：登录态获取高摩擦、多账号靠快照切号易覆盖、token 过期无感知、无统一看板。
- 已确认技术选型：MyGo v0.10（`github.com/egoist/mygo`），纯 Go、系统 WebView、Go 方法生成 TS 客户端。本地尚未安装 Go / bun / node，需在实现阶段安装。
- 已确认 MyGo 能力：提供 `CookiesModule`（List/Set/Delete/Clear + CookieFilter），可从 webview 读取第三方页面 cookie——登录态捕获可行；webview 可 `LoadURL` 加载任意 https 页面。
- 三个 MVP 平台在 autosign 中的机制（作为 adapter 参考）：
  - 豆包：cookie `sessionid`/`sessionid_ss`，签到需 Playwright 渲染 `doubao.com/pc/agent-explore`（Samantha UA）。
  - Trae：客户端加密 JWT，纯 HTTP POST `api.trae.cn/trae/api/v2/ug/checkin_credits/{status,claim}`。
  - MiniMax：mcode auth.json 的 OAuth token（accessToken + refreshToken 自动续期 + 请求签名），纯 HTTP 调 `agent.minimaxi.com`。
- MyGo webview 加载第三方页面时该页为 untrusted（不能调 Go bound methods），但 `CookiesModule` 是 Go 侧 API，可主动读取——捕获流程在 Go 后端驱动，不依赖页面回调。

## Functional Requirements

### 账号与登录态
- **FR-1**：用户可添加账号：选择平台（豆包/Trae/MiniMax/CodeBuddy/千问办公）+ 输入账号别名，创建一条账号记录。
- **FR-2**：添加账号后，应用打开一个独立 webview 窗口加载该平台登录页，用户正常完成登录；登录成功后应用自动捕获该平台登录态（豆包：域名 cookie；Trae：客户端 token；MiniMax：OAuth token）并存入该账号专属目录。
- **FR-3**：每个账号的登录态存储在独立路径，账号之间互不读取、互不覆盖。
- **FR-4**：用户可删除账号（连同其登录态文件）。
- **FR-5**：用户可对某账号触发"重新登录/续期"：打开该账号的 webview 窗口，登录后刷新其登录态文件。

### 签到执行
- **FR-6**：用户可手动触发某账号的某平台签到，立即看到结果（成功/已签/失败 + 原因）。
- **FR-7**：应用按可配置的每日时间自动签到所有启用的账号+平台。
- **FR-8**：签到结果（成功/已签/失败、失败诊断、时间）按账号+平台持久化，供看板展示。
- **FR-9**：签到执行通过平台 adapter 抽象层调用；MVP 的 adapter 可桥接 autosign 已验证的 Python 脚本（subprocess），后续逐步原生 Go 重写。adapter 输入为该账号登录态文件路径，输出为统一 JSON 结果。

### 看板与提醒
- **FR-10**：主看板以表格展示账号的今日状态；MVP 中一个账号绑定一个平台，因此以「账号」为行，「平台 / 登录态 / 今日状态 / 当前积分 / 本次获得 / 操作」为列（多平台同号的矩阵视图列为后续）。
- **FR-11**：点击失败单元格，展示可读的失败诊断（如"登录态过期"、"地区限制"等 adapter 返回的 diag）。
- **FR-12**：检测到账号登录态即将过期（依据 token 过期时间或签到失败诊断为"未登录/过期"）时，在看板标注并提供"去续期"入口（对应 FR-5）。
- **FR-13**：账号展示名优先使用平台可解析的身份（MiniMax 昵称/脱敏手机号），否则回退到用户别名；别名可随时重命名。
- **FR-14**：看板分列展示「当前余额」与「本次签到获得」；仅在平台能提供余额时显示余额，其余显示「—」，不把单次奖励冒充总资产。
- **FR-15**：添加账号使用弹窗向导（平台卡片 + 登录说明 + 可选别名），不再使用顶部单行表单。
- **FR-16**：行内直接呈现失败原因与「签到/续期」主操作；身份、余额、报告、诊断、历史与重命名/导入/启停/删除收纳在详情面板。
- **FR-17**：无账号时提供空状态引导（添加账号 → 完成登录 → 设置每日时间）。
- **FR-18**：应用在 Linux 桌面（任务栏/窗口）显示自己的图标；`mygo dev` 与生产构建一致，不得回退到默认/空白图标。
- **FR-19**：按账号累计统计「通过本软件签到成功获得的积分」并在看板与详情中显示；累计值持久化、单调递增，不受历史记录条数上限影响。
- **FR-20**：支持 CodeBuddy 与千问办公：CodeBuddy 从本机插件登录态导入；千问办公调用 autosign 的 `login` 打开浏览器登录并保存 storage_state。两者的签到结果映射为「当前积分」（CodeBuddy `total_credits`、千问 `daily_credits`），不冒充「本次获得」。
- **FR-21**：每日定时首轮执行后，对结果为 `INACTIVE / NETWORK / ERROR / PENDING` 的账号每 30 分钟自动重试，直到成功或 23:30；`NO_AUTH / NO_SESSION` 不自动重试，避免无效重复。
- **FR-22**：程序内展示的版本号以 git tag 为唯一来源，并在窗口标题、托盘提示与看板头部可见；Go 源码与配置中不再存在第二处需要手工同步的版本字面值。开发构建附带 commit 短哈希与 `-dirty` 标记，使运行中的二进制可回溯到具体提交。

## Non-Functional Requirements
- **NFR-1（安全）**：所有登录态文件以 0600 权限存储在用户本地数据目录；任何日志/输出不得打印 cookie/token 明文。
- **NFR-2（隐私）**：账号凭据不上传任何服务器；签到请求直连平台官方端点。
- **NFR-3（可靠性）**：单个账号/平台签到失败不影响其他账号签到；定时任务有重试与错误隔离。
- **NFR-4（可维护）**：平台 adapter 可插拔，新增平台只需实现 adapter 接口，不改动核心调度与看板。
- **NFR-5（性能）**：看板加载 < 2 秒（本地数据）；手动签到单次响应 < 15 秒（含网络）。
- **NFR-6（跨平台）**：MyGo 单二进制，至少在 Linux（开发机 Ubuntu）可运行；macOS/Windows 构建列为后续。

## Constraints
- **Technical**：MyGo v0.10（纯 Go，系统 WebView）；前端 TypeScript + Vite；签到适配层 MVP 桥接 autosign Python 脚本（需 Python 3 + playwright 环境，复用 autosign 现有 .venv）。
- **Business**：本地工具，不涉及用户账号上传；需告知用户代签到可能违反平台协议。
- **Dependencies**：Go >= 1.22、bun 或 node（前端构建）、autosign 的 .venv（MVP 签到桥接）、MyGo CLI（`go run github.com/egoist/mygo/cmd/mygo@latest`）。

## Assumptions
- MyGo 的 `CookiesModule.List(CookieFilter{Domain: ...})` 能读取 webview 中第三方域名的 cookie（实现阶段 Task 2 验证；若不行则降级为在 webview 注入 JS 读取 document.cookie 并通过事件回传，但 httpOnly cookie 读不到——此为风险项，见 Open Questions）。
- 豆包签到的 Playwright 渲染可由 autosign 现有脚本完成，Go 通过 subprocess 调用并传 `DOUBAO_STATE_FILE` 指向账号目录；MyGo 捕获的 cookie 文件格式需兼容 autosign 的 storage_state JSON（或做格式转换）。
- 用户在同一时刻只在一个 webview 窗口里登录一个账号（捕获完即关窗），因此共享 webview cookie jar 不会导致账号间污染；捕获后主动 Clear 对应域名 cookie。
- Trae 客户端 token 的读取逻辑（加密存储解密）可从 autosign `trae_signin.py` 迁移或桥接。

## Acceptance Criteria

### AC-1：账号添加与登录态自动捕获（豆包）
- **Type**: `rule`
- **Given**：用户已安装应用，点击"添加账号"选择豆包并命名为"b"
- **When**：应用打开豆包登录 webview 窗口，用户用豆包 App 扫码并确认登录
- **Then**：应用检测到 `sessionid`/`sessionid_ss` cookie，自动保存到 `accounts/b/doubao.cookies.json`（0600），账号列表中该账号显示"已连接"
- **Pass Condition**：捕获文件存在且包含 `sessionid`；看板该单元格状态不为"未登录"
- **Evidence**：`accounts/b/doubao.cookies.json` 文件存在 + cookie 名列表包含 sessionid；应用日志显示捕获成功（不打印 cookie 值）

### AC-2：多账号登录态隔离
- **Type**: `rule`
- **Given**：已存在账号"a"（豆包已连接）
- **When**：添加账号"b"并登录另一豆包账号，完成捕获
- **Then**：`accounts/a/` 与 `accounts/b/` 的豆包 cookie 内容不同（不同 sessionid），互不覆盖
- **Pass Condition**：两个文件的 sessionid 值不同；删除 b 不影响 a
- **Evidence**：对比两文件 sessionid 哈希不同

### AC-3：手动签到成功（Trae）
- **Type**: `rule`
- **Given**：账号"a"已连接 Trae（token 有效）
- **When**：用户在看板点击该单元格"立即签到"
- **Then**：应用调用 Trae adapter，返回签到结果（成功或今日已签），看板更新状态
- **Pass Condition**：签到结果 JSON 中 result ∈ {OK, ALREADY}；看板单元格显示 ✅
- **Evidence**：adapter 输出 JSON + 看板状态变化截图/日志

### AC-4：签到失败诊断可读（豆包地区限制或过期）
- **Type**: `rule`
- **Given**：某账号豆包登录态过期
- **When**：触发签到
- **Then**：adapter 返回失败 + diag 指明原因（如 NO_AUTH/过期），看板单元格标红，点击展示诊断文本与"去续期"按钮
- **Pass Condition**：结果 result ∉ {OK, ALREADY} 且 diag 非空；看板显示续期入口
- **Evidence**：adapter 输出 + 看板 UI 状态

### AC-5：定时签到调度
- **Type**: `rule`
- **Given**：配置每日 09:00 自动签到，账号"a"启用豆包+Trae
- **When**：到达 09:00（或手动触发"运行全部"模拟）
- **Then**：豆包与 Trae 各签到一次，结果分别记录，互不影响
- **Pass Condition**：两个平台各产生一条签到记录；一个失败不阻断另一个
- **Evidence**：签到历史记录两条 + 调度日志

### AC-6：登录态文件权限安全
- **Type**: `rule`
- **Given**：任意账号已连接
- **When**：检查其登录态文件
- **Then**：文件权限为 0600，属主为当前用户
- **Pass Condition**：`ls -l` 显示 `-rw-------`
- **Evidence**：ls 输出

### AC-7：凭据不出现在日志
- **Type**: `rule`
- **Given**：执行任意签到或捕获
- **When**：查看应用日志与 adapter 输出
- **Then**：不出现 cookie 值、token、sessionid 明文
- **Pass Condition**：grep 日志无 sessionid= / Bearer 后 token 明文
- **Evidence**：grep 结果为空

### AC-8：看板信息架构可用性
- **Type**: `rubric`
- **Dimension**: 主看板一眼看清"今天每个账号每个平台签了没"
- **Scale**: 1-5
- **Anchors**: 1 = 混乱需点进多层才知道状态；3 = 能看清但布局有明显浪费或需横向滚动；5 = 表格行列清晰、状态色直观、失败可一键展开诊断
- **Pass Threshold**: >= 4
- **Evidence**: 看板截图 + 简短走查说明

### AC-9：账号接入流程顺畅度
- **Type**: `rubric`
- **Dimension**: 从"添加账号"到"登录态捕获成功"的无摩擦程度
- **Scale**: 1-5
- **Anchors**: 1 = 需手工找文件/改配置/多次重试；3 = 有引导但偶尔需重试；5 = 选平台→登录→自动捕获，一次成功，失败有明确提示
- **Pass Threshold**: >= 4
- **Evidence**: 走查录屏/步骤记录

### AC-10：账号身份展示与命名
- **Type**: `rule`
- **Given**：用户接入一个 MiniMax 账号
- **When**：连接完成或点击「刷新账号信息」
- **Then**：账号展示名自动填充为平台昵称，副标题展示脱敏手机号/邮箱；用户可重命名别名
- **Pass Condition**：`displayName` 非空，`identifier` 形如 `192****8925` 或脱敏邮箱，且存储中不存在完整手机号/邮箱
- **Evidence**：`accounts.json` 中账号字段 + 脱敏函数单测

### AC-11：当前余额与本次获得分离
- **Type**: `rule`
- **Given**：Trae 账号已连接且已有历史余额
- **When**：运行签到后查看看板
- **Then**：「当前积分」显示平台返回的总积分；「本次获得」显示本次新增（未知时为「—」）；豆包/MiniMax 无余额来源时「当前积分」显示「—」
- **Pass Condition**：Trae 运行后 `hasBalance=true` 且余额等于 adapter 返回值；不支持的平台不伪造余额
- **Evidence**：`TestRunAllIsolation` 输出 + 看板截图

### AC-12：交互可用性（弹窗向导 / 行内状态 / 详情 / 空状态）
- **Type**: `rubric`
- **Dimension**: 添加账号、查看状态、处理失败的交互清晰度
- **Scale**: 1-5
- **Anchors**: 1 = 需要猜下一步、操作拥挤、失败不可读；3 = 功能齐全但层级一般；5 = 弹窗向导清晰、主操作突出、失败原因内联且可一键续期、空状态有三步引导
- **Pass Threshold**: >= 4
- **Evidence**: 用户复看记录 + 截图

### AC-13：Linux 桌面图标
- **Type**: `rule`
- **Pass Condition**: `mygo dev` 启动后 `.mygo/dev/linux-amd64/signhub-dev.png` 存在且与 `resources/icon-dev.png` 一致；`~/.local/share/applications/signhub-dev.desktop` 的 `Icon=` 指向该文件；窗口在任务栏显示品牌图标而非默认图标
- **Evidence**: 启动后文件检查 + `desktop-file-validate` + 用户目视确认

### AC-14：本软件累计获得
- **Type**: `rule`
- **Pass Condition**: 每次 `CLAIMED` 且带本次获得积分时，账号 `earnedCredits` 增加对应值；`ALREADY/PENDING/ERROR` 不增加；重启后数值保留；看板「累计获得」列与详情「本软件累计获得」一致
- **Evidence**: `go test ./...`（`TestStoreEarnedCreditsAccumulate`）+ 界面复看

### AC-15：CodeBuddy / 千问办公
- **Type**: `rule`
- **Pass Condition**: 添加弹窗出现两个新平台；CodeBuddy 能从本机插件登录态导入并签到成功，看板「当前积分」显示 `total_credits`；千问办公能拉起浏览器完成登录并在看板显示 `daily_credits`；失败时展示可操作的错误原因
- **Evidence**: 真实账号各跑一次 + 看板截图/复看

### AC-16：未开放自动重试
- **Type**: `rule`
- **Pass Condition**: 首轮结果为 `INACTIVE` 的账号在 30 分钟后被自动重跑；`NO_AUTH/NO_SESSION` 不重试；23:30 后停止；重试成功后不再重跑
- **Evidence**: `go test ./...`（`TestRetryableResult` / `TestLatestRecordsByAccount`）+ 观察到 Trae 账号被自动重跑

### AC-17：版本来自 tag 且程序内可见
- **Type**: `rule`
- **Pass Condition**: 在 `v0.1.0` tag 上构建，产物命名为 `0.1.0` 且二进制内注入同一版本；`main.go` 不再调用 `SetVersion` 覆盖注入值；无 git 或无 tag 时回落到基线版本而不是空串；头部副标题与窗口标题都出现版本，形如 `v0.1.0 (2e6f2d0)`
- **Evidence**: `go test ./...`（`TestFormatVersion` / `TestAppInfoNeverEmpty`）+ 对照实验：`mygo build -version 9.9.9-sentinel` 后二进制内 `strings` 命中哨兵、原 describe 值消失


## Open Questions
- [x] ~~MyGo `CookiesModule` 是否支持按域名过滤读取第三方 httpOnly cookie？~~ **已验证（Task 2）**：支持，`session.Cookies.List(CookieFilter{Domain:"doubao.com"})` 可读到 `sessionid` 且 `HTTPOnly=true`。架构确定：**每账号一个 `mygo.NewSession(name)` 独立会话**，天然隔离 cookie/storage，并可 `Set` 导入 autosign 的 storage_state 完成续期。
- [x] ~~豆包签到：桥接 autosign Python 脚本还是 Go 原生？~~ **已定**：MVP 用 subprocess 桥接 autosign `.venv`，adapter 契约稳定后再评估原生重写。
- [x] ~~Trae token 读取在 Linux 是否可行？~~ **已验证**：Linux `~/.config/Trae CN/User/globalStorage/storage.json` 可被 autosign 脚本解密并签到成功。
- [x] ~~项目名称是否定为 `signhub`？~~ **已定**：仓库 `/home/sjz/Codes/signhub`，应用名 SignHub。
- [x] ~~定时签到时间默认值与是否需要开机自启（托盘常驻）？~~ **已解决**：默认 09:00；关闭窗口改为隐藏到托盘（Task「add tray icon and menu functionality」），托盘菜单提供「开机自启」开关，开机启动时 `Hidden: WasOpenedAtLogin()` 直接驻留托盘，不再退出进程。
- [x] ~~豆包当前总余额无公开接口，是否需要通过登录页 DOM 抓取？~~ **已调研（2026-12-03）**：签到活动接口 `alice/ug/campaign/v3/detail` 的 `progress.total_amount` 即页面「累计获得额度」（实测 9900），但**不是剩余可用余额**；真实余额在「设置－订阅与额度管理」，未找到对应接口。用户决定**暂不显示**。MiniMax 仅有 7 天签到面板，无总积分字段，用户决定**先不处理**；Trae 已显示真实总积分。
