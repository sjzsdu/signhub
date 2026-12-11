import { AccountService, MetaService, SigninService, events } from "./mygo";
import type { Account, PlatformInfo, SigninRecord } from "./mygo";

const $ = <T extends HTMLElement>(selector: string) => document.querySelector<T>(selector)!;

let accounts: Account[] = [];
let platforms: PlatformInfo[] = [];
let todayByAccount = new Map<string, SigninRecord>();
let history: SigninRecord[] = [];
let selected: string | null = null;
let runningAll = false;
let busyIds = new Set<string>();
let modalPlatform: string | null = null;
let minimaxLoginSource: "auto" | "file" = "auto";
let currentDay = localDay();

function localDay(): string {
  const d = new Date();
  const month = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${d.getFullYear()}-${month}-${day}`;
}

// The dashboard only keeps today's records. When the app stays open across
// midnight those records belong to yesterday, so clear them as soon as the
// local date changes instead of showing "已签" until the next run.
function checkDayRollover(): void {
  const today = localDay();
  if (today === currentDay) return;
  currentDay = today;
  toast("新的一天，已更新今日签到状态");
  void load();
}

const RESULT_LABELS: Record<string, string> = {
  CLAIMED: "签到成功",
  ALREADY: "今日已签到",
  PENDING: "今日待签到",
  INACTIVE: "活动未开放",
  NO_SESSION: "登录态失效",
  NO_AUTH: "未连接",
  NETWORK: "网络异常",
  ERROR: "签到失败",
};

const PLATFORM_NAMES: Record<string, string> = {
  doubao: "豆包",
  trae: "Trae",
  minimax: "MiniMax",
  codebuddy: "CodeBuddy",
  modelscope: "魔搭 ModelScope",
  jimeng: "即梦AI",
  kling: "可灵AI",
};

type PillKind = "ok" | "pending" | "error" | "idle";

interface Status {
  kind: PillKind;
  label: string;
}

function statusOf(rec: SigninRecord | undefined): Status {
  if (!rec) return { kind: "idle", label: "待签到" };
  const r = rec.result.toUpperCase();
  if (r === "OK" || r === "CLAIMED" || r === "ALREADY") return { kind: "ok", label: "已签" };
  if (r === "PENDING" || r === "INACTIVE") return { kind: "pending", label: "未开放·自动重试" };
  return { kind: "error", label: "失败" };
}

function loginOf(acc: Account): Status {
  if (!acc.connected) return { kind: "idle", label: "未连接" };
  if (acc.needsRenewal) return { kind: "error", label: "需续期" };
  return { kind: "ok", label: "已连接" };
}

function labelOf(acc: Account): string {
  return acc.displayName || acc.name;
}

function subOf(acc: Account): string {
  const parts: string[] = [];
  if (acc.identifier) parts.push(acc.identifier);
  if (acc.displayName && acc.displayName !== acc.name) parts.push(acc.name);
  if (parts.length === 0) parts.push(acc.name);
  return parts.join(" · ");
}

function pill(status: Status): string {
  return `<span class="pill ${status.kind}">${status.label}</span>`;
}

function escapeHtml(value: string): string {
  return value
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

function shortTime(iso: string): string {
  return iso ? iso.replace("T", " ").slice(0, 19) : "—";
}

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

let toastTimer: number | undefined;

function toast(message: string, ms = 4500): void {
  const el = $("#toast");
  el.textContent = message;
  el.hidden = false;
  if (toastTimer !== undefined) window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    el.hidden = true;
  }, ms);
}

async function load(): Promise<void> {
  currentDay = localDay();
  accounts = await AccountService.list();
  const today = await SigninService.today();
  history = await SigninService.history(30);
  todayByAccount = new Map();
  for (const rec of today) {
    if (!todayByAccount.has(rec.accountId)) todayByAccount.set(rec.accountId, rec);
  }
  if (selected && !accounts.some((a) => a.id === selected)) selected = null;
  render();
}

function render(): void {
  const hasAccounts = accounts.length > 0;
  $("#emptyState").hidden = hasAccounts;
  $("#board").hidden = !hasAccounts;

  const signed = accounts.filter((a) => statusOf(todayByAccount.get(a.id)).kind === "ok").length;
  const renewal = accounts.filter((a) => a.needsRenewal).length;
  const summary = hasAccounts
    ? `共 ${accounts.length} 个账号 · 今日已签 ${signed} 个${renewal ? ` · 需续期 ${renewal} 个` : ""}`
    : "";
  $("#boardSummary").textContent = summary || "还没有账号";

  const tbody = $("#rows");
  tbody.innerHTML = accounts
    .map((acc) => {
      const rec = todayByAccount.get(acc.id);
      const status = statusOf(rec);
      const login = loginOf(acc);
      const busy = busyIds.has(acc.id) || runningAll;
      const signed = status.kind === "ok";
      const note = status.kind === "error" || login.kind === "error" ? (rec?.report || acc.lastError) : "";
      return `
        <tr data-id="${escapeHtml(acc.id)}" class="${acc.id === selected ? "selected" : ""}">
          <td>
            <span class="acc-name">${escapeHtml(labelOf(acc))}</span>
            <span class="acc-sub">${escapeHtml(subOf(acc))}</span>
          </td>
          <td>${escapeHtml(PLATFORM_NAMES[acc.platform] ?? acc.platform)}</td>
          <td>${pill(login)}</td>
          <td>
            ${pill(status)}
            ${note ? `<span class="status-note" title="${escapeHtml(note)}">${escapeHtml(note)}</span>` : ""}
          </td>
          <td>${acc.hasBalance ? String(acc.balance) : "—"}</td>
          <td>${rec?.hasCredits ? `+${rec.credits}` : "—"}</td>
          <td>${acc.earnedCredits > 0 ? String(acc.earnedCredits) : "0"}</td>
          <td class="right">
            <div class="actions">
              <button class="small" data-action="signin" ${busy || signed ? "disabled" : ""}>${busy ? "签到中…" : signed ? "已签到" : "签到"}</button>
              <button class="small" data-action="renew">${acc.connected ? "续期" : "连接"}</button>
            </div>
          </td>
        </tr>`;
    })
    .join("");
  renderDetail();
}

function renderDetail(): void {
  const modal = $("#detailModal");
  const panel = $("#detail");
  const acc = accounts.find((a) => a.id === selected);
  if (!acc) {
    modal.hidden = true;
    panel.innerHTML = "";
    return;
  }
  const rec = todayByAccount.get(acc.id);
  const status = statusOf(rec);
  const login = loginOf(acc);
  const records = history.filter((r) => r.accountId === acc.id).slice(0, 6);
  const historyHtml = records
    .map(
      (r) =>
        `<li><span class="res">${escapeHtml(r.result)}</span><span>${escapeHtml(
          shortTime(r.at),
        )}</span><span>${escapeHtml(r.report)}</span></li>`,
    )
    .join("");
  const diag = rec?.diag
    ? `<details class="diag-box"><summary>查看诊断信息</summary><pre class="diag">${escapeHtml(rec.diag)}</pre></details>`
    : "";
  const report = rec?.report ? `<p class="report">${escapeHtml(rec.report)}</p>` : "";
  const lastError = acc.lastError
    ? `<p class="report">最近错误：${escapeHtml(acc.lastError)}</p>`
    : "";
  modal.hidden = false;
  panel.innerHTML = `
    <div class="detail-head">
      <div>
        <h2>${escapeHtml(labelOf(acc))}</h2>
        <p class="subtle">${escapeHtml(PLATFORM_NAMES[acc.platform] ?? acc.platform)}${
          acc.identifier ? ` · ${escapeHtml(acc.identifier)}` : ""
        } · 别名 ${escapeHtml(acc.name)}</p>
      </div>
      <div class="actions">
        <button class="small" data-action="signin" data-id="${escapeHtml(acc.id)}" ${status.kind === "ok" ? "disabled" : ""}>${status.kind === "ok" ? "今日已签到" : "立即签到"}</button>
        <button class="small" data-action="renew" data-id="${escapeHtml(acc.id)}">${
          acc.connected ? "去续期 / 重新连接" : "连接账号"
        }</button>
        ${
          acc.platform === "minimax"
            ? `<button class="small" data-action="profile" data-id="${escapeHtml(acc.id)}">刷新账号信息</button>`
            : ""
        }
        <button class="small" data-action="rename" data-id="${escapeHtml(acc.id)}">重命名</button>
        <button class="small" data-action="import" data-id="${escapeHtml(acc.id)}">导入凭据文件</button>
        <button class="small" data-action="toggle" data-id="${escapeHtml(acc.id)}">${
          acc.enabled ? "停用" : "启用"
        }</button>
        <button class="small danger" data-action="delete" data-id="${escapeHtml(acc.id)}">删除账号</button>
      </div>
    </div>
    <div class="detail-grid">
      <p class="meta">登录态：<b>${login.label}</b></p>
      <p class="meta">今日状态：<b>${status.label}</b></p>
      <p class="meta">当前积分：<b>${acc.hasBalance ? acc.balance : "—"}</b></p>
      <p class="meta">本次获得：<b>${rec?.hasCredits ? `+${rec.credits}` : "—"}</b></p>
      <p class="meta">本软件累计获得：<b>${acc.earnedCredits > 0 ? acc.earnedCredits : 0}</b></p>
      <p class="meta">签到时间：<b>${rec ? escapeHtml(shortTime(rec.at)) : "—"}</b></p>
      <p class="meta">耗时：<b>${rec ? `${rec.durationMs} ms` : "—"}</b></p>
      <p class="meta">信息更新：<b>${acc.profileUpdatedAt ? escapeHtml(shortTime(acc.profileUpdatedAt)) : "—"}</b></p>
      <p class="meta">凭据文件：<b>${escapeHtml(acc.credentialFile)}</b></p>
    </div>
    ${report}
    ${lastError}
    ${diag}
    ${historyHtml ? `<ul class="history-list">${historyHtml}</ul>` : ""}
  `;
}

function closeDetail(): void {
  selected = null;
  render();
}

async function signin(id: string): Promise<void> {
  const acc = accounts.find((a) => a.id === id);
  if (!acc || busyIds.has(id) || statusOf(todayByAccount.get(id)).kind === "ok") return;
  busyIds.add(id);
  render();
  try {
    const rec = await SigninService.run(id);
    toast(`${labelOf(acc)}：${RESULT_LABELS[rec.result] ?? rec.result} · ${rec.report}`, 7000);
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
  } finally {
    busyIds.delete(id);
    render();
  }
}

async function connect(id: string, fresh = false): Promise<void> {
  const acc = accounts.find((a) => a.id === id);
  if (!acc) return;
  try {
    const msg = fresh ? await AccountService.connectFresh(id) : await AccountService.connect(id);
    toast(msg, 8000);
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
  }
}

async function remove(id: string): Promise<void> {
  const acc = accounts.find((a) => a.id === id);
  if (!acc) return;
  if (!window.confirm(`删除账号「${labelOf(acc)}」及其本地登录态？`)) return;
  try {
    await AccountService.delete(id);
    if (selected === id) selected = null;
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
  }
}

async function toggle(id: string): Promise<void> {
  const acc = accounts.find((a) => a.id === id);
  if (!acc) return;
  try {
    await AccountService.setEnabled(id, !acc.enabled);
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
  }
}

async function rename(id: string): Promise<void> {
  const acc = accounts.find((a) => a.id === id);
  if (!acc) return;
  const value = window.prompt("新的账号别名", acc.name);
  if (value === null) return;
  try {
    await AccountService.updateAlias(id, value);
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
  }
}

async function refreshProfile(id: string): Promise<void> {
  try {
    await AccountService.refreshProfile(id);
    toast("账号信息已刷新", 4000);
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
  }
}

async function importCredential(id: string): Promise<void> {
  try {
    const msg = await AccountService.importCredential(id);
    toast(msg, 7000);
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
  }
}

function handleAction(action: string, id: string): void {
  switch (action) {
    case "signin":
      void signin(id);
      break;
    case "renew":
      void connect(id, true);
      break;
    case "delete":
      void remove(id);
      break;
    case "toggle":
      void toggle(id);
      break;
    case "rename":
      void rename(id);
      break;
    case "profile":
      void refreshProfile(id);
      break;
    case "import":
      void importCredential(id);
      break;
  }
}

function openModal(): void {
  modalPlatform = null;
  minimaxLoginSource = "auto";
  $<HTMLInputElement>("#accName").value = "";
  $<HTMLInputElement>('input[name="minimaxLoginSource"][value="auto"]').checked = true;
  $("#confirmAdd").setAttribute("disabled", "disabled");
  renderPlatformCards();
  updateAddForm();
  $("#addModal").hidden = false;
}

function closeModal(): void {
  $("#addModal").hidden = true;
}

function renderPlatformCards(): void {
  $("#platformCards").innerHTML = platforms
    .map(
      (p) => `
      <button class="platform-card ${modalPlatform === p.id ? "selected" : ""}" data-platform="${escapeHtml(p.id)}">
        <span class="p-name">${escapeHtml(p.name)}</span>
        <span class="p-desc">${escapeHtml(p.loginHint)}</span>
      </button>`,
    )
    .join("");
}

function updateAddForm(): void {
  const isMinimax = modalPlatform === "minimax";
  $("#minimaxLoginSource").hidden = !isMinimax;
  const info = platforms.find((p) => p.id === modalPlatform);
  let hint = info?.loginHint ?? "选择平台后查看登录方式";
  if (isMinimax) {
    hint = minimaxLoginSource === "file"
      ? "添加后选择已有 MiniMax JSON 登录态文件，不会自动读取本机当前账号。"
      : "优先读取本机 MiniMax 登录态；未找到时会打开新账号登录流程。";
  }
  $("#platformHint").textContent = hint;
  $("#confirmAdd").textContent = isMinimax && minimaxLoginSource === "file" ? "添加并导入" : "添加并连接";
}

function pickPlatform(id: string): void {
  modalPlatform = id;
  renderPlatformCards();
  updateAddForm();
  $("#confirmAdd").removeAttribute("disabled");
}

function defaultAlias(platform: string): string {
  const name = PLATFORM_NAMES[platform] ?? platform;
  return `${name}-${accounts.length + 1}`;
}

async function confirmAdd(): Promise<void> {
  if (!modalPlatform) return;
  const platform = modalPlatform;
  const useCredentialFile = platform === "minimax" && minimaxLoginSource === "file";
  const input = $<HTMLInputElement>("#accName");
  const alias = input.value.trim() || defaultAlias(platform);
  const button = $<HTMLButtonElement>("#confirmAdd");
  button.disabled = true;
  button.textContent = useCredentialFile ? "正在导入…" : "正在连接…";
  try {
    const acc = await AccountService.create(alias, platform);
    closeModal();
    await load();
    const msg = useCredentialFile
      ? await AccountService.importCredential(acc.id)
      : await AccountService.connect(acc.id);
    toast(msg, 9000);
    await load();
  } catch (err) {
    toast(errorText(err), 8000);
    button.disabled = false;
  } finally {
    button.textContent = useCredentialFile ? "添加并导入" : "添加并连接";
  }
}

function bindUi(): void {
  $("#addBtn").addEventListener("click", openModal);
  $("#emptyAddBtn").addEventListener("click", openModal);
  $("#closeModal").addEventListener("click", closeModal);
  $("#cancelAdd").addEventListener("click", closeModal);
  $("#platformCards").addEventListener("click", (event) => {
    const card = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-platform]");
    if (card?.dataset.platform) pickPlatform(card.dataset.platform);
  });
  $("#confirmAdd").addEventListener("click", () => void confirmAdd());
  $("#minimaxLoginSource").addEventListener("change", (event) => {
    const input = event.target as HTMLInputElement;
    if (input.name !== "minimaxLoginSource" || !input.checked) return;
    minimaxLoginSource = input.value === "file" ? "file" : "auto";
    updateAddForm();
  });
  $("#addModal").addEventListener("click", (event) => {
    if (event.target === $("#addModal")) closeModal();
  });

  $("#rows").addEventListener("click", (event) => {
    const target = event.target as HTMLElement;
    const row = target.closest<HTMLTableRowElement>("tr[data-id]");
    if (!row?.dataset.id) return;
    const id = row.dataset.id;
    const button = target.closest<HTMLButtonElement>("button[data-action]");
    if (button?.dataset.action) {
      event.stopPropagation();
      handleAction(button.dataset.action, id);
      return;
    }
    selected = id;
    render();
  });

  $("#closeDetail").addEventListener("click", closeDetail);
  $("#detailModal").addEventListener("click", (event) => {
    if (event.target === $("#detailModal")) closeDetail();
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !$("#detailModal").hidden) closeDetail();
  });

  $("#detail").addEventListener("click", (event) => {
    const button = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-action]");
    if (!button?.dataset.action || !button.dataset.id) return;
    handleAction(button.dataset.action, button.dataset.id);
  });

  $("#runAll").addEventListener("click", async () => {
    if (runningAll) return;
    runningAll = true;
    const button = $<HTMLButtonElement>("#runAll");
    button.disabled = true;
    button.textContent = "运行中…";
    render();
    toast("正在签到所有启用账号…", 180000);
    try {
      const records = await SigninService.runAll();
      toast(`运行完成，共 ${records.length} 个账号`, 6000);
      await load();
    } catch (err) {
      toast(errorText(err), 8000);
    } finally {
      runningAll = false;
      button.disabled = false;
      button.textContent = "运行全部";
      render();
    }
  });

  $("#dailyTime").addEventListener("change", async (event) => {
    const value = (event.target as HTMLInputElement).value;
    if (!value) return;
    try {
      await AccountService.setDailyTime(value);
    } catch (err) {
      toast(errorText(err), 8000);
    }
  });

  events.accountChanged.on(() => void load());
  events.signinCompleted.on(() => void load());
  events.notify.on((message) => toast(message, 6000));
}

const TAGLINE = "多账号积分资产管家";

// 版本号的唯一来源是 git tag（见 mygo.config.ts），拼接规则在 Go 侧统一生成，
// 这里只负责展示。取不到时保留静态副标题——它只是装饰信息，不该影响看板。
async function renderAppInfo(): Promise<void> {
  try {
    const info = await MetaService.appInfo();
    const el = $<HTMLElement>("#tagline");
    const parts = [TAGLINE];
    if (info.label) parts.push(info.label);
    if (info.dev) parts.push("开发版");
    el.textContent = parts.join(" · ");
    el.title = info.version
      ? `版本 ${info.version}${info.commit ? `，构建自 ${info.commit}` : ""}（来自 git tag）`
      : "";
  } catch {
    /* 保留 HTML 里的静态副标题 */
  }
}

async function init(): Promise<void> {
  try {
    platforms = await AccountService.platforms();
    const settings = await AccountService.getSettings();
    $<HTMLInputElement>("#dailyTime").value = settings.dailyTime || "09:00";
    bindUi();
    void renderAppInfo();
    await load();
    window.setInterval(checkDayRollover, 30_000);
    window.addEventListener("focus", checkDayRollover);
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden) checkDayRollover();
    });
  } catch (err) {
    toast("初始化失败：" + errorText(err), 12000);
  }
}

void init();
