import { AccountService, ContactService, MetaService, SigninService, events } from "./mygo";
import type { Account, Contact, PlatformInfo, SigninRecord } from "./mygo";

const $ = <T extends HTMLElement>(selector: string) => document.querySelector<T>(selector)!;

let accounts: Account[] = [];
let contacts: Contact[] = [];
let platforms: PlatformInfo[] = [];
let todayByAccount = new Map<string, SigninRecord>();
let history: SigninRecord[] = [];
let selected: string | null = null;
let runningAll = false;
let busyIds = new Set<string>();
let modalPlatform: string | null = null;
let modalContactId = "";
let minimaxLoginSource: "auto" | "file" = "auto";
let currentDay = localDay();
let platformFilter = "";
let contactFilter = "";
let editingContactId: string | null = null;
let aliasTouched = false;
type ViewMode = "cards" | "table";
let viewMode: ViewMode = readViewMode();

const VIEW_KEY = "signhub.view";

function readViewMode(): ViewMode {
  try {
    return localStorage.getItem(VIEW_KEY) === "table" ? "table" : "cards";
  } catch {
    return "cards";
  }
}

function saveViewMode(): void {
  try {
    localStorage.setItem(VIEW_KEY, viewMode);
  } catch {
    /* 存储不可用时只在本次会话生效 */
  }
}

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
  DEVICE_LIMIT: "设备名额已占用",
  DEVICE_REJECTED: "设备身份被拒",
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
  if (r === "DEVICE_LIMIT") return { kind: "error", label: "设备占用" };
  if (r === "DEVICE_REJECTED") return { kind: "error", label: "设备被拒" };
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

function maskPhone(value: string): string {
  const digits = value.replace(/\D/g, "");
  if (digits.length < 7) return "";
  const d = digits.length > 11 ? digits.slice(-11) : digits;
  return `${d.slice(0, 3)}****${d.slice(-4)}`;
}

function maskEmail(value: string): string {
  const email = value.trim();
  const at = email.lastIndexOf("@");
  if (at <= 0) return "";
  const local = email.slice(0, at);
  const domain = email.slice(at + 1);
  if (local.length <= 2) return `**@${domain}`;
  return `${local.slice(0, 2)}***@${domain}`;
}

function contactChannels(contact: Contact): string {
  return [maskPhone(contact.phone), maskEmail(contact.email)].filter(Boolean).join(" · ");
}

function contactLabel(contact: Contact): string {
  return contact.name.trim() || maskPhone(contact.phone) || maskEmail(contact.email) || "未命名身份";
}

function contactTitle(contact: Contact): string {
  const label = contactLabel(contact);
  const channels = contactChannels(contact);
  return channels && channels !== label ? `${label} · ${channels}` : label;
}

function contactOf(acc: Account): Contact | undefined {
  if (!acc.contactId) return undefined;
  return contacts.find((c) => c.id === acc.contactId);
}

function contactChip(acc: Account): string {
  const contact = contactOf(acc);
  return contact ? `<span class="contact-chip">${escapeHtml(contactLabel(contact))}</span>` : "";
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
  const [accountList, today, historyRecords, contactList] = await Promise.all([
    AccountService.list(),
    SigninService.today(),
    SigninService.history(30),
    ContactService.list(),
  ]);
  accounts = accountList;
  history = historyRecords;
  contacts = contactList;
  todayByAccount = new Map();
  for (const rec of today) {
    if (!todayByAccount.has(rec.accountId)) todayByAccount.set(rec.accountId, rec);
  }
  if (selected && !accounts.some((a) => a.id === selected)) selected = null;
  if (platformFilter && !accounts.some((a) => a.platform === platformFilter)) platformFilter = "";
  if (contactFilter && contactFilter !== "__none__" && !contacts.some((c) => c.id === contactFilter)) {
    contactFilter = "";
  }
  render();
}

function render(): void {
  const hasAccounts = accounts.length > 0;
  $("#emptyState").hidden = hasAccounts;
  $("#board").hidden = !hasAccounts;
  $("#viewToggle").hidden = !hasAccounts;

  const signed = accounts.filter((a) => statusOf(todayByAccount.get(a.id)).kind === "ok").length;
  const renewal = accounts.filter((a) => a.needsRenewal).length;
  const summary = hasAccounts
    ? `共 ${accounts.length} 个账号 · 今日已签 ${signed} 个${renewal ? ` · 需续期 ${renewal} 个` : ""}`
    : "";
  $("#boardSummary").textContent = summary || "还没有账号";

  renderFilters();

  const visible = accounts.filter((a) => {
    if (platformFilter && a.platform !== platformFilter) return false;
    if (!contactFilter) return true;
    if (contactFilter === "__none__") return !a.contactId;
    return a.contactId === contactFilter;
  });

  $("#cards").innerHTML = visible.map((acc) => renderCard(acc)).join("");
  $("#rows").innerHTML = visible.map((acc) => renderRow(acc)).join("");

  $("#cards").hidden = viewMode !== "cards";
  $("#tableBoard").hidden = viewMode !== "table";
  for (const button of document.querySelectorAll<HTMLButtonElement>("#viewToggle button[data-view]")) {
    const active = button.dataset.view === viewMode;
    button.classList.toggle("active", active);
    button.setAttribute("aria-pressed", String(active));
  }

  renderDetail();
}

function renderFilters(): void {
  const counts = new Map<string, number>();
  for (const acc of accounts) counts.set(acc.platform, (counts.get(acc.platform) ?? 0) + 1);

  const order = platforms.map((p) => p.id);
  const platformIds = [...counts.keys()].sort((a, b) => {
    const ia = order.indexOf(a);
    const ib = order.indexOf(b);
    return (ia === -1 ? Number.MAX_SAFE_INTEGER : ia) - (ib === -1 ? Number.MAX_SAFE_INTEGER : ib);
  });

  const chips = [
    `<button type="button" class="filter-chip ${platformFilter === "" ? "active" : ""}" data-platform="">
      全部<span>${accounts.length}</span>
    </button>`,
  ];
  for (const platform of platformIds) {
    const name = PLATFORM_NAMES[platform] ?? platform;
    chips.push(`
      <button type="button" class="filter-chip ${platformFilter === platform ? "active" : ""}" data-platform="${escapeHtml(platform)}">
        ${escapeHtml(name)}<span>${counts.get(platform) ?? 0}</span>
      </button>`);
  }

  const contactOptions = [
    `<option value="" ${contactFilter === "" ? "selected" : ""}>所有身份</option>`,
    `<option value="__none__" ${contactFilter === "__none__" ? "selected" : ""}>未关联身份</option>`,
    ...contacts.map(
      (c) => `<option value="${escapeHtml(c.id)}" ${contactFilter === c.id ? "selected" : ""}>${escapeHtml(
        contactTitle(c),
      )}</option>`,
    ),
  ];
  $("#filters").innerHTML =
    chips.join("") +
    `<select class="filter-select" data-contact-filter aria-label="按身份筛选">${contactOptions.join("")}</select>`;
}

interface CardData {
  rec: SigninRecord | undefined;
  status: Status;
  login: Status;
  busy: boolean;
  signed: boolean;
  note: string;
}

function cardData(acc: Account): CardData {
  const rec = todayByAccount.get(acc.id);
  const status = statusOf(rec);
  const login = loginOf(acc);
  return {
    rec,
    status,
    login,
    busy: busyIds.has(acc.id) || runningAll,
    signed: status.kind === "ok",
    note: status.kind === "error" || login.kind === "error" ? rec?.report || acc.lastError : "",
  };
}

function renderCard(acc: Account): string {
  const { rec, status, login, busy, signed, note } = cardData(acc);
  return `
    <article class="acc-card ${acc.id === selected ? "selected" : ""}" data-id="${escapeHtml(acc.id)}" tabindex="0" role="group" aria-label="查看 ${escapeHtml(labelOf(acc))} 详情">
      <div class="card-top">
        <span class="platform-badge">${escapeHtml(PLATFORM_NAMES[acc.platform] ?? acc.platform)}</span>
        <div class="card-pills">
          ${!acc.enabled ? '<span class="pill idle">已停用</span>' : ""}
          ${pill(login)}
          ${pill(status)}
        </div>
      </div>
      <div class="card-identity">
        <div class="name-row">
          <span class="acc-name">${escapeHtml(labelOf(acc))}</span>
          ${contactChip(acc)}
        </div>
        <span class="acc-sub">${escapeHtml(subOf(acc))}</span>
      </div>
      <dl class="card-stats">
        <div><dt>当前积分</dt><dd>${acc.hasBalance ? String(acc.balance) : "—"}</dd></div>
        <div><dt>本次获得</dt><dd class="gain">${rec?.hasCredits ? `+${rec.credits}` : "—"}</dd></div>
        <div><dt>本软件累计</dt><dd>${acc.earnedCredits > 0 ? String(acc.earnedCredits) : "0"}</dd></div>
      </dl>
      ${note ? `<span class="status-note" title="${escapeHtml(note)}">${escapeHtml(note)}</span>` : ""}
      <div class="card-actions">
        <button class="small primary" data-action="signin" ${busy || signed ? "disabled" : ""}>${busy ? "签到中…" : signed ? "已签到" : "签到"}</button>
        <button class="small" data-action="renew">${acc.connected ? "续期" : "连接"}</button>
      </div>
    </article>`;
}

function renderRow(acc: Account): string {
  const { rec, status, login, busy, signed, note } = cardData(acc);
  return `
    <tr data-id="${escapeHtml(acc.id)}" class="${acc.id === selected ? "selected" : ""}">
      <td>
        <div class="name-row">
          <span class="acc-name">${escapeHtml(labelOf(acc))}</span>
          ${contactChip(acc)}
        </div>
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
  const contactOptions = contacts
    .map(
      (c) =>
        `<option value="${escapeHtml(c.id)}" ${acc.contactId === c.id ? "selected" : ""}>${escapeHtml(
          contactTitle(c),
        )}</option>`,
    )
    .join("");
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
      <p class="meta">关联身份：<select class="contact-select" data-action="set-contact" data-id="${escapeHtml(
        acc.id,
      )}" aria-label="关联身份"><option value="">未关联身份</option>${contactOptions}</select></p>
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

async function setContact(id: string, contactId: string): Promise<void> {
  try {
    await AccountService.setContact(id, contactId);
    toast("身份关联已更新", 4000);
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
  modalContactId = "";
  aliasTouched = false;
  minimaxLoginSource = "auto";
  $<HTMLInputElement>("#accName").value = "";
  $<HTMLInputElement>('input[name="minimaxLoginSource"][value="auto"]').checked = true;
  $("#confirmAdd").setAttribute("disabled", "disabled");
  renderAccountContactOptions();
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

function selectedModalContact(): Contact | undefined {
  return contacts.find((c) => c.id === modalContactId);
}

function renderAccountContactOptions(): void {
  const select = $<HTMLSelectElement>("#accContact");
  const options = [`<option value="">不关联身份</option>`].concat(
    contacts.map((c) => `<option value="${escapeHtml(c.id)}">${escapeHtml(contactTitle(c))}</option>`),
  );
  select.innerHTML = options.join("");
  if (modalContactId && !contacts.some((c) => c.id === modalContactId)) modalContactId = "";
  select.value = modalContactId;
}

function updateAliasSuggestion(): void {
  if (aliasTouched) return;
  const input = $<HTMLInputElement>("#accName");
  input.value = modalPlatform ? defaultAlias(modalPlatform, selectedModalContact()) : "";
}

function pickPlatform(id: string): void {
  modalPlatform = id;
  renderPlatformCards();
  updateAddForm();
  updateAliasSuggestion();
  $("#confirmAdd").removeAttribute("disabled");
}

function defaultAlias(platform: string, contact?: Contact): string {
  const name = PLATFORM_NAMES[platform] ?? platform;
  if (contact) return `${name}-${contactLabel(contact)}`;
  return `${name}-${accounts.length + 1}`;
}

async function confirmAdd(): Promise<void> {
  if (!modalPlatform) return;
  const platform = modalPlatform;
  const contact = selectedModalContact();
  const useCredentialFile = platform === "minimax" && minimaxLoginSource === "file";
  const input = $<HTMLInputElement>("#accName");
  const alias = input.value.trim() || defaultAlias(platform, contact);
  if (contact && accounts.some((a) => a.platform === platform && a.contactId === contact.id)) {
    const name = PLATFORM_NAMES[platform] ?? platform;
    if (!window.confirm(`身份「${contactLabel(contact)}」已经关联了一个 ${name} 账号，仍要添加吗？`)) return;
  }
  const button = $<HTMLButtonElement>("#confirmAdd");
  button.disabled = true;
  button.textContent = useCredentialFile ? "正在导入…" : "正在连接…";
  try {
    const acc = await AccountService.create(alias, platform, contact?.id ?? "");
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

function openContactsModal(): void {
  resetContactForm();
  renderContacts();
  $("#contactsModal").hidden = false;
}

function closeContactsModal(): void {
  $("#contactsModal").hidden = true;
  resetContactForm();
}

function resetContactForm(): void {
  editingContactId = null;
  $<HTMLInputElement>("#contactName").value = "";
  $<HTMLInputElement>("#contactPhone").value = "";
  $<HTMLInputElement>("#contactEmail").value = "";
  $<HTMLButtonElement>("#saveContact").textContent = "添加身份";
  $("#cancelContactEdit").hidden = true;
  $("#contactFormHint").textContent = "手机号和邮箱至少填写一项。";
}

function renderContacts(): void {
  const list = $("#contactList");
  $("#contactEmpty").hidden = contacts.length > 0;
  list.innerHTML = contacts
    .map((c) => {
      const linked = accounts.filter((a) => a.contactId === c.id).length;
      return `
        <li data-contact-id="${escapeHtml(c.id)}">
          <div class="contact-info">
            <span class="contact-name">${escapeHtml(contactLabel(c))}</span>
            <span class="contact-channels">${escapeHtml(contactChannels(c) || "未填写联系方式")}</span>
          </div>
          <span class="contact-count">${linked ? `${linked} 个账号` : "未关联"}</span>
          <div class="actions">
            <button class="small" data-contact-action="edit">编辑</button>
            <button class="small danger" data-contact-action="delete">删除</button>
          </div>
        </li>`;
    })
    .join("");
}

function editContact(id: string): void {
  const contact = contacts.find((c) => c.id === id);
  if (!contact) return;
  editingContactId = id;
  $<HTMLInputElement>("#contactName").value = contact.name;
  $<HTMLInputElement>("#contactPhone").value = contact.phone;
  $<HTMLInputElement>("#contactEmail").value = contact.email;
  $<HTMLButtonElement>("#saveContact").textContent = "保存修改";
  $("#cancelContactEdit").hidden = false;
  $("#contactFormHint").textContent = `正在编辑「${contactLabel(contact)}」。`;
}

async function saveContact(): Promise<void> {
  const name = $<HTMLInputElement>("#contactName").value.trim();
  const phone = $<HTMLInputElement>("#contactPhone").value.trim();
  const email = $<HTMLInputElement>("#contactEmail").value.trim();
  const button = $<HTMLButtonElement>("#saveContact");
  button.disabled = true;
  try {
    if (editingContactId) {
      await ContactService.update(editingContactId, name, phone, email);
    } else {
      await ContactService.create(name, phone, email);
    }
    await load();
    renderContacts();
    renderAccountContactOptions();
    resetContactForm();
  } catch (err) {
    toast(errorText(err), 8000);
  } finally {
    button.disabled = false;
  }
}

async function deleteContact(id: string): Promise<void> {
  const contact = contacts.find((c) => c.id === id);
  if (!contact) return;
  const linked = accounts.filter((a) => a.contactId === id).length;
  const suffix = linked ? `关联的 ${linked} 个账号会保留，但不再关联身份。` : "";
  if (!window.confirm(`删除身份「${contactLabel(contact)}」？${suffix}`)) return;
  try {
    await ContactService.delete(id);
    if (editingContactId === id) resetContactForm();
    await load();
    renderContacts();
    renderAccountContactOptions();
  } catch (err) {
    toast(errorText(err), 8000);
  }
}

function bindUi(): void {
  $("#addBtn").addEventListener("click", openModal);
  $("#emptyAddBtn").addEventListener("click", openModal);
  $("#contactsBtn").addEventListener("click", openContactsModal);
  $("#manageContacts").addEventListener("click", openContactsModal);
  $("#closeModal").addEventListener("click", closeModal);
  $("#cancelAdd").addEventListener("click", closeModal);
  $("#accContact").addEventListener("change", (event) => {
    modalContactId = (event.target as HTMLSelectElement).value;
    updateAliasSuggestion();
  });
  $("#accName").addEventListener("input", () => {
    aliasTouched = true;
  });
  $("#closeContacts").addEventListener("click", closeContactsModal);
  $("#closeContactsBtn").addEventListener("click", closeContactsModal);
  $("#cancelContactEdit").addEventListener("click", resetContactForm);
  $("#saveContact").addEventListener("click", () => void saveContact());
  for (const id of ["#contactName", "#contactPhone", "#contactEmail"]) {
    $(id).addEventListener("keydown", (event) => {
      if (event.key !== "Enter") return;
      event.preventDefault();
      void saveContact();
    });
  }
  $("#contactsModal").addEventListener("click", (event) => {
    if (event.target === $("#contactsModal")) closeContactsModal();
  });
  $("#contactList").addEventListener("click", (event) => {
    const target = event.target as HTMLElement;
    const item = target.closest<HTMLLIElement>("li[data-contact-id]");
    const button = target.closest<HTMLButtonElement>("button[data-contact-action]");
    if (!item?.dataset.contactId || !button?.dataset.contactAction) return;
    if (button.dataset.contactAction === "edit") {
      editContact(item.dataset.contactId);
    } else if (button.dataset.contactAction === "delete") {
      void deleteContact(item.dataset.contactId);
    }
  });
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

  $("#cards").addEventListener("click", (event) => {
    const target = event.target as HTMLElement;
    const card = target.closest<HTMLElement>("article[data-id]");
    if (!card?.dataset.id) return;
    const id = card.dataset.id;
    const button = target.closest<HTMLButtonElement>("button[data-action]");
    if (button?.dataset.action) {
      event.stopPropagation();
      handleAction(button.dataset.action, id);
      return;
    }
    selected = id;
    render();
  });

  $("#cards").addEventListener("keydown", (event) => {
    if (event.key !== "Enter" && event.key !== " ") return;
    const target = event.target as HTMLElement;
    if (target.closest("button")) return;
    const card = target.closest<HTMLElement>("article[data-id]");
    if (!card?.dataset.id) return;
    event.preventDefault();
    selected = card.dataset.id;
    render();
  });

  $("#filters").addEventListener("click", (event) => {
    const chip = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-platform]");
    if (!chip) return;
    platformFilter = chip.dataset.platform ?? "";
    render();
  });

  $("#filters").addEventListener("change", (event) => {
    const select = (event.target as HTMLElement).closest<HTMLSelectElement>("select[data-contact-filter]");
    if (!select) return;
    contactFilter = select.value;
    render();
  });

  $("#viewToggle").addEventListener("click", (event) => {
    const button = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-view]");
    if (!button?.dataset.view) return;
    const mode = button.dataset.view === "table" ? "table" : "cards";
    if (mode === viewMode) return;
    viewMode = mode;
    saveViewMode();
    render();
  });

  $("#closeDetail").addEventListener("click", closeDetail);
  $("#detailModal").addEventListener("click", (event) => {
    if (event.target === $("#detailModal")) closeDetail();
  });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    if (!$("#contactsModal").hidden) {
      closeContactsModal();
      return;
    }
    if (!$("#detailModal").hidden) {
      closeDetail();
      return;
    }
    if (!$("#addModal").hidden) closeModal();
  });

  $("#detail").addEventListener("click", (event) => {
    const button = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-action]");
    if (!button?.dataset.action || !button.dataset.id) return;
    handleAction(button.dataset.action, button.dataset.id);
  });

  $("#detail").addEventListener("change", (event) => {
    const select = (event.target as HTMLElement).closest<HTMLSelectElement>('select[data-action="set-contact"]');
    if (!select?.dataset.id) return;
    void setContact(select.dataset.id, select.value);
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
