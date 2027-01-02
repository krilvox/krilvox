import { I18N, LANGS, THEMES, ACCENTS, BACKEND_MAP } from "./i18n.js";

const wails = window.wails;
const call = (method, ...args) => wails.Call.ByName("main.KVService." + method, ...args);

const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

let state = null;
let activeTab = "tunnels";
let modal = null;
let lastToastId = 0;
let updateCheckPending = false;
let updateCheckPrevStatus = "";
let previewTimer = null;
let uiLang = "ru";
const $ = (sel) => document.querySelector(sel);

/* ---------- Язык и тема ---------- */

function t(key, params) {
  const dict = I18N[uiLang] || I18N.ru;
  let s = dict[key];
  if (s === undefined) s = I18N.ru[key];
  if (s === undefined) return key;
  if (params) {
    for (const [k, v] of Object.entries(params)) s = s.split("{" + k + "}").join(String(v));
  }
  return s;
}

function tArr(key) {
  const dict = I18N[uiLang] || I18N.ru;
  return dict[key] || I18N.ru[key] || [];
}

// Сообщения бэкенда приходят по-русски — переводим известные фразы и шаблоны.
const BACKEND_PATTERNS_EN = [
  [/^«(.+)» подключён$/, "“$1” connected"],
  [/^«(.+)» отключён$/, "“$1” disconnected"],
  [/^Импортирован «(.+)»$/, "Imported “$1”"],
  [/^конфликт маршрутов: префикс (.+) уже используется туннелем «(.+)».*$/, "Route conflict: prefix $1 is already used by tunnel “$2” — disconnect it or change the routes"],
  [/^(.+) перекрыт профилем «(.+)» \(выше приоритет\)$/, "$1 is overridden by profile “$2” (higher priority)"],
  [/^(.+) перекрывает профиль «(.+)»$/, "$1 overrides profile “$2”"],
  [/^все маршруты перекрыты более приоритетными профилями — туннель не получит трафик$/, "All routes are overridden by higher-priority profiles — the tunnel will receive no traffic"],
  [/^маршрут (.+) не входит в AllowedIPs — WireGuard не примет такой трафик$/, "Route $1 is outside AllowedIPs — WireGuard will not accept such traffic"],
  [/^не удалось разрешить маски хостов: (.+)$/, "Failed to resolve host masks: $1"],
  [/^«(.+)»: не разрешились маски хостов: (.+)$/, "“$1”: host masks failed to resolve: $2"],
  [/^нужны права администратора.*$/, "Administrator rights required: restart Krilvox as administrator"],
  [/^Проверка обновлений Krilvox…$/, "Checking for Krilvox updates…"],
  [/^Доступна версия (.+)$/, "Version $1 available"],
  [/^Установлена последняя версия \((.+)\)$/, "You are on the latest version ($1)"],
  [/^Доступно обновление Krilvox (.+)$/, "Krilvox update $1 available"],
  [/^Установлена последняя версия Krilvox$/, "You are on the latest Krilvox version"],
  [/^Обновление Krilvox: (.*)$/, "Krilvox update: $1"],
  [/^Ошибка: (.*)$/, "Error: $1"],
  [/^Автозапуск включён$/, "Startup enabled"],
  [/^Автозапуск выключен$/, "Startup disabled"],
  [/^Автозапуск: (.*)$/, "Startup: $1"],
  [/^Загрузка обновления…$/, "Downloading update…"],
  [/^Установка обновления…$/, "Installing update…"],
  [/^Обновление не требуется$/, "No update needed"],
];

function locBackend(s) {
  if (!s || uiLang === "ru") return s;
  const key = BACKEND_MAP[s];
  if (key) return t(key);
  for (const [re, repl] of BACKEND_PATTERNS_EN) {
    if (re.test(s)) return s.replace(re, repl);
  }
  return s;
}

const PREFS_KEY = "krilvox.prefs";

function loadPrefs() {
  let p = {};
  try { p = JSON.parse(localStorage.getItem(PREFS_KEY) || "{}") || {}; } catch (e) { p = {}; }
  return {
    language: LANGS.includes(p.language) ? p.language : "ru",
    theme: THEMES.includes(p.theme) ? p.theme : "dark",
    accent: ACCENTS.includes(p.accent) ? p.accent : "red",
  };
}

let prefs = loadPrefs();

function savePrefs() {
  try { localStorage.setItem(PREFS_KEY, JSON.stringify(prefs)); } catch (e) { /* нет доступа к хранилищу */ }
}

const VIEW_KEY = "krilvox.view";

function loadView() {
  let v = {};
  try { v = JSON.parse(localStorage.getItem(VIEW_KEY) || "{}") || {}; } catch (e) { v = {}; }
  return {
    favorites: Array.isArray(v.favorites) ? v.favorites.filter((x) => typeof x === "string") : [],
    filter: ["all", "working", "connected", "offline", "favorites"].includes(v.filter) ? v.filter : "all",
    sort: ["default", "ping", "name", "status"].includes(v.sort) ? v.sort : "default",
    search: typeof v.search === "string" ? v.search : "",
  };
}

let listView = loadView();

function saveView() {
  try { localStorage.setItem(VIEW_KEY, JSON.stringify(listView)); } catch (e) { /* нет доступа к хранилищу */ }
}

function isFav(id) { return listView.favorites.includes(id); }

function toggleFav(id) {
  if (isFav(id)) listView.favorites = listView.favorites.filter((x) => x !== id);
  else listView.favorites = [...listView.favorites, id];
  saveView();
  const fav = isFav(id);
  const title = t(fav ? "list.unfav" : "list.fav");
  document.querySelectorAll('.fav-hero[data-value="' + CSS.escape(id) + '"]').forEach((b) => {
    b.classList.toggle("on", fav);
    b.title = title;
    b.setAttribute("aria-label", title);
    const path = b.querySelector("path");
    if (path) path.setAttribute("fill", fav ? "currentColor" : "none");
  });
  renderList();
}

function themeIcon(theme) {
  if (theme === "dark") {
    return `<svg viewBox="0 0 20 20" fill="none"><path d="M15.5 12.6A6.5 6.5 0 0 1 7.4 4.5a6.5 6.5 0 1 0 8.1 8.1Z" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round"/></svg>`;
  }
  return `<svg viewBox="0 0 20 20" fill="none"><circle cx="10" cy="10" r="3.6" stroke="currentColor" stroke-width="1.7"/><path d="M10 1.8v2.4M10 15.8v2.4M1.8 10h2.4M15.8 10h2.4M4.2 4.2l1.7 1.7M14.1 14.1l1.7 1.7M15.8 4.2l-1.7 1.7M5.9 14.1l-1.7 1.7" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>`;
}

function applyStaticI18n() {
  document.querySelectorAll("[data-i18n]").forEach((el) => { el.textContent = t(el.dataset.i18n); });
  document.querySelectorAll("[data-i18n-placeholder]").forEach((el) => { el.placeholder = t(el.dataset.i18nPlaceholder); });
  document.querySelectorAll("[data-i18n-title]").forEach((el) => {
    const v = t(el.dataset.i18nTitle);
    el.title = v;
    el.setAttribute("aria-label", v);
  });
}

function langFlag(lang) {
  if (lang === "ru") {
    return `<svg class="flag-svg" viewBox="0 0 24 16" width="18" height="12" aria-hidden="true"><rect width="24" height="16" fill="#fff"/><rect y="5.33" width="24" height="5.34" fill="#0039a6"/><rect y="10.67" width="24" height="5.33" fill="#d52b1e"/></svg>`;
  }
  return `<svg class="flag-svg" viewBox="0 0 24 16" width="18" height="12" aria-hidden="true"><rect width="24" height="16" fill="#012169"/><path d="M0 0l24 16M24 0L0 16" stroke="#fff" stroke-width="3.2"/><path d="M0 0l24 16M24 0L0 16" stroke="#c8102e" stroke-width="1.4"/><path d="M12 0v16M0 8h24" stroke="#fff" stroke-width="5"/><path d="M12 0v16M0 8h24" stroke="#c8102e" stroke-width="3"/></svg>`;
}

function applyPrefs() {
  uiLang = prefs.language;
  document.documentElement.dataset.theme = prefs.theme;
  prefs.accent = "red";
  document.documentElement.dataset.accent = "red";
  document.documentElement.lang = prefs.language;
  const langBtn = $("#btn-lang");
  if (langBtn) langBtn.innerHTML = langFlag(prefs.language);
  const themeBtn = $("#btn-theme");
  if (themeBtn) themeBtn.innerHTML = themeIcon(prefs.theme);
}

let pendingPrefs = false;
let prefsServerLoaded = false;

function setPrefs(patch, persist = true) {
  const next = { ...prefs, ...patch };
  prefs = {
    language: LANGS.includes(next.language) ? next.language : prefs.language,
    theme: THEMES.includes(next.theme) ? next.theme : prefs.theme,
    accent: "red",
  };
  applyPrefs();
  savePrefs();
  applyStaticI18n();
  renderList();
  renderDetails();
  renderLogs();
  renderAbout();
  if (modal) renderModal(true);
  const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
  if (p) drawSpeedChart(p);
  if (persist && window.wails) {
    pendingPrefs = true;
    call("SetUIPrefs", prefs.language, prefs.theme, prefs.accent)
      .catch(() => { showToast({ kind: "warning", text: t("toast.prefsSaveFailed") }); })
      .finally(() => { pendingPrefs = false; });
  }
}

// Значения из state применяются только при первом получении состояния:
// иначе запоздавший state откатывал бы только что выбранные язык/тему.
function syncPrefsFromState(st) {
  if (!st || pendingPrefs || prefsServerLoaded) return;
  prefsServerLoaded = true;
  const next = {
    language: LANGS.includes(st.language) ? st.language : prefs.language,
    theme: THEMES.includes(st.theme) ? st.theme : prefs.theme,
    accent: "red",
  };
  if (next.language === prefs.language && next.theme === prefs.theme && next.accent === prefs.accent) return;
  prefs = next;
  applyPrefs();
  savePrefs();
  applyStaticI18n();
}

/* ---------- Форматирование ---------- */

function formatBytes(n) {
  n = Number(n) || 0;
  const units = tArr("unitsBytes");
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n.toFixed(0) : n.toFixed(n >= 100 ? 0 : n >= 10 ? 1 : 2)) + " " + units[i];
}

function formatBps(bps) {
  bps = Number(bps) || 0;
  const units = tArr("unitsBps");
  let i = 0;
  while (bps >= 1000 && i < units.length - 1) { bps /= 1000; i++; }
  return (i === 0 ? bps.toFixed(0) : bps.toFixed(bps >= 100 ? 0 : bps >= 10 ? 1 : 2)) + " " + units[i];
}

function formatTime(unix) {
  if (!unix) return t("time.never");
  const d = new Date(unix * 1000);
  try {
    return new Intl.DateTimeFormat(uiLang === "ru" ? "ru-RU" : "en-GB", {
      day: "2-digit", month: "2-digit", year: "numeric", hour: "2-digit", minute: "2-digit",
    }).format(d);
  } catch (e) {
    const p = (x) => String(x).padStart(2, "0");
    return `${p(d.getDate())}.${p(d.getMonth() + 1)}.${d.getFullYear()} ${p(d.getHours())}:${p(d.getMinutes())}`;
  }
}

function statusIcon(status) {
  switch (status) {
    case "connected":
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="9" style="fill:var(--green)"/><path d="M5.5 10.5l3 3 6-7" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    case "connecting":
    case "disconnecting":
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="9" style="fill:var(--amber)"/><path d="M10 5v5l3 3" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>`;
    case "error":
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="9" style="fill:var(--danger)"/><path d="M10 5.5v6M10 14.5v.01" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>`;
    default:
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="8" fill="none" style="stroke:var(--faint)" stroke-width="2"/></svg>`;
  }
}

function statusLabel(status) {
  switch (status) {
    case "connected": return t("status.connected");
    case "connecting": return t("status.connecting");
    case "disconnecting": return t("status.disconnecting");
    case "error": return t("status.error");
    default: return t("status.disconnected");
  }
}

/* ---------- Подсветка редактора ---------- */

const AWG_KEYS = new Set(["jc", "jmin", "jmax", "s1", "s2", "s3", "s4", "h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5", "headerprotectionkey", "packetprotectionkey"]);

function highlightConfig(text) {
  const trimmed = text.trimStart();
  if (trimmed.startsWith("{")) return highlightJSON(text);
  if (/^[a-z0-9]+:\/\//i.test(trimmed)) return highlightURI(text);
  return highlightINI(text);
}

function highlightJSON(text) {
  let out = "";
  const re = /("(?:[^"\\]|\\.)*")(\s*:)?|\b(true|false|null)\b|(-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)/g;
  let last = 0, m;
  while ((m = re.exec(text))) {
    out += esc(text.slice(last, m.index));
    if (m[1] !== undefined) {
      out += m[2] ? `<span class="hl-k">${esc(m[1])}</span><span class="hl-p">${esc(m[2])}</span>` : `<span class="hl-str">${esc(m[1])}</span>`;
    } else if (m[3]) {
      out += `<span class="hl-kw">${esc(m[3])}</span>`;
    } else {
      out += `<span class="hl-num">${esc(m[4])}</span>`;
    }
    last = re.lastIndex;
  }
  return out + esc(text.slice(last));
}

function highlightURI(text) {
  const lines = text.split("\n");
  return lines.map((line) => {
    const m = line.match(/^([a-z0-9]+):\/\/(.*)$/i);
    if (!m) return esc(line);
    return `<span class="hl-kw">${esc(m[1])}</span><span class="hl-p">://</span><span class="hl-str">${esc(m[2])}</span>`;
  }).join("\n");
}

function highlightINI(text) {
  const lines = text.split("\n");
  return lines.map((line) => {
    const t0 = line.trimStart();
    const indent = line.slice(0, line.length - t0.length);
    if (t0.startsWith("#") || t0.startsWith(";")) return indent + `<span class="hl-com">${esc(t0)}</span>`;
    if (t0.startsWith("[") && t0.endsWith("]")) return indent + `<span class="hl-sec">${esc(t0)}</span>`;
    const eq = t0.indexOf("=");
    if (eq > 0) {
      const key = t0.slice(0, eq).trim();
      const rest = t0.slice(eq + 1);
      const lead = rest.match(/^\s*/)[0];
      const val = rest.trim();
      const kcls = AWG_KEYS.has(key.toLowerCase()) ? "hl-awg" : "hl-k";
      let vhtml;
      const cAt = val.search(/\s[#;]/);
      const valuePart = cAt >= 0 ? val.slice(0, cAt) : val;
      const commentPart = cAt >= 0 ? val.slice(cAt) : "";
      if (/^-?\d+$/.test(valuePart)) vhtml = `<span class="hl-num">${esc(valuePart)}</span>`;
      else vhtml = `<span class="hl-str">${esc(valuePart)}</span>`;
      return `${indent}<span class="${kcls}">${esc(key)}</span><span class="hl-p"> =</span>${esc(lead)}${vhtml}<span class="hl-com">${esc(commentPart)}</span>`;
    }
    return esc(line);
  }).join("\n");
}

function updateEditorHighlight() {
  if (!modal || modal.type !== "editor") return;
  const ta = $("#editor-ta"), hl = $("#editor-hl");
  if (!ta || !hl) return;
  hl.innerHTML = highlightConfig(ta.value) + "\n";
  if (hl.parentElement) {
    hl.parentElement.scrollTop = ta.scrollTop;
    hl.parentElement.scrollLeft = ta.scrollLeft;
  }
}

/* ---------- Список туннелей ---------- */

function riCode(a, b) {
  return String.fromCharCode(a.codePointAt(0) - 0x1F1E6 + 65, b.codePointAt(0) - 0x1F1E6 + 65).toLowerCase();
}

function flagImg(code, cls) {
  return `<img class="${cls || "flag-img"}" src="flags/${code}.svg" alt="" onerror="this.style.display='none'">`;
}

// Имена могут содержать флаговые эмодзи (🇩🇪): заменяем их на SVG-флаги,
// потому что в Windows WebView2 они рисуются буквами.
function renderWithFlags(text) {
  return esc(text).replace(/([\u{1F1E6}-\u{1F1FF}])([\u{1F1E6}-\u{1F1FF}])/gu, (m, a, b) => flagImg(riCode(a, b), "flag-inline"));
}

function profileParts(name) {
  const src = String(name || "");
  const fm = src.match(/^\s*([\u{1F1E6}-\u{1F1FF}])([\u{1F1E6}-\u{1F1FF}])\s*/u);
  if (fm) {
    const label = src.slice(fm[0].length).trim();
    return { flag: riCode(fm[1], fm[2]), icon: "", label: label || src.trim() };
  }
  const m = src.match(/^\s*((?:\p{Extended_Pictographic})(?:[\uFE0E\uFE0F]|\u200D\p{Extended_Pictographic})*)\s*/u);
  if (m && m[0].trim()) {
    const label = src.slice(m[0].length).trim();
    return { flag: "", icon: m[1], label: label || src.trim() };
  }
  return { flag: "", icon: "", label: src };
}

function signalBars(n) {
  return `<svg class="signal" viewBox="0 0 16 14" width="16" height="14" aria-hidden="true">${[4, 7, 10, 13].map((h, i) => `<rect x="${i * 4}" y="${14 - h}" width="2.6" height="${h}" rx="0.8" fill="${i < n ? "currentColor" : "var(--bar-off)"}"/>`).join("")}</svg>`;
}

function latencyMeta(p) {
  const ms = p.latencyMs || 0;
  if (ms > 0) {
    const cls = ms <= 150 ? "fast" : ms <= 350 ? "mid" : "slow";
    const bars = ms <= 80 ? 4 : ms <= 150 ? 3 : ms <= 350 ? 2 : 1;
    return `<span class="row-meta ${cls}"><span class="ping">${ms} ms</span>${signalBars(bars)}</span>`;
  }
  return `<span class="row-meta muted">${signalBars(0)}</span>`;
}

let lastListKey = "";

function profileWorking(p) {
  return p.status === "connected" || (p.latencyMs || 0) > 0;
}

function sortProfiles(list) {
  const arr = list.slice();
  const statusOrder = { connected: 0, connecting: 1, disconnecting: 2, error: 3, disconnected: 4 };
  if (listView.sort === "ping") {
    arr.sort((a, b) => {
      const la = a.latencyMs || 0, lb = b.latencyMs || 0;
      if (!la && !lb) return 0;
      if (!la) return 1;
      if (!lb) return -1;
      return la - lb;
    });
  } else if (listView.sort === "name") {
    arr.sort((a, b) => String(a.name).localeCompare(String(b.name), uiLang === "ru" ? "ru" : "en"));
  } else if (listView.sort === "status") {
    arr.sort((a, b) => (statusOrder[a.status || "disconnected"] ?? 9) - (statusOrder[b.status || "disconnected"] ?? 9));
  }
  return arr;
}

function tunnelRowHtml(p) {
  const parts = profileParts(p.name);
  const st = p.status || "disconnected";
  const dot = st === "connected" || st === "connecting" || st === "error" ? `<i class="row-dot ${esc(st)}"></i>` : "";
  const icon = parts.flag ? flagImg(parts.flag) : parts.icon ? `<span class="flag-emoji">${esc(parts.icon)}</span>` : `<img src="shield.png" alt="" />`;
  return `<div class="tunnel-row ${p.id === state.selectedId ? "selected" : ""} st-${esc(st)}" data-action="select" data-value="${esc(p.id)}" title="${esc(p.name)}">
    <span class="row-flag">${icon}${dot}</span>
    <span class="name">${renderWithFlags(parts.label)}</span>
    ${latencyMeta(p)}
  </div>`;
}

function renderList() {
  const el = $("#tunnel-list");
  if (!state) return;
  const delBtn = $("#btn-delete");
  if (delBtn) delBtn.disabled = !state.selectedId;
  const sortSel = $("#tunnel-sort");
  if (sortSel && sortSel.value !== listView.sort) sortSel.value = listView.sort;
  const searchEl = $("#tunnel-search");
  if (searchEl && document.activeElement !== searchEl && searchEl.value !== listView.search) searchEl.value = listView.search;
  const profiles = state.profiles || [];
  const q = listView.search.trim().toLowerCase();
  const filtered = sortProfiles(profiles.filter((p) => {
    if (listView.filter === "favorites" && !isFav(p.id)) return false;
    if (listView.filter === "working" && !profileWorking(p)) return false;
    if (listView.filter === "connected" && p.status !== "connected" && p.status !== "connecting") return false;
    if (listView.filter === "offline" && profileWorking(p)) return false;
    if (q) {
      const hay = [p.name, profileServer(p), p.summary || "", p.engineLabel || ""].join(" ").toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  }));
  updateFilterButton(filtered.length, profiles.length, q);
  renderFilterMenu();
  const listKey = uiLang + "|" + (state.selectedId || "") + "|" + listView.filter + "|" + listView.sort + "|" + listView.search + "|" + listView.favorites.join(",") + "|" + filtered.map((p) => [p.id, p.name, p.status || "", p.latencyMs || 0, p.subscriptionId || "", p.summary || "", p.engineLabel || ""].join("~")).join("|");
  if (listKey === lastListKey) return;
  lastListKey = listKey;
  const prevScroll = el.scrollTop;
  if (!profiles.length) {
    el.innerHTML = `<div class="empty-hint">${esc(t("list.empty1"))}<br>${esc(t("list.empty2"))}</div>`;
    return;
  }
  if (!filtered.length) {
    el.innerHTML = `<div class="empty-hint">${esc(t("list.noMatch"))}</div>`;
    el.scrollTop = prevScroll;
    return;
  }
  el.innerHTML = filtered.map(tunnelRowHtml).join("");
  el.scrollTop = prevScroll;
}

/* ---------- Фильтр списка ---------- */

const FILTER_KEYS = {
  all: "filter.all",
  working: "filter.working",
  connected: "filter.connected",
  offline: "filter.offline",
  favorites: "filter.favorites",
};

function filterOptions() {
  return ["all", "working", "connected", "offline", "favorites"];
}

function updateFilterButton(count, total, query) {
  const btn = $("#filter-toggle");
  if (!btn) return;
  const badge = $("#filter-count");
  const filtering = listView.filter !== "all" || !!query;
  btn.classList.toggle("has-filter", filtering);
  if (badge) {
    badge.textContent = String(count);
    badge.classList.toggle("hidden", !filtering);
  }
  const label = listView.filter !== "all" ? t(FILTER_KEYS[listView.filter]) : t("filter.title");
  btn.title = filtering ? `${label}: ${count}` : t("filter.title");
  btn.setAttribute("aria-label", btn.title);
}

function renderFilterMenu() {
  const menu = $("#filter-menu");
  if (!menu) return;
  const profiles = state ? (state.profiles || []) : [];
  menu.innerHTML = filterOptions().map((key) => {
    const active = listView.filter === key;
    const count = profiles.filter((p) => {
      if (key === "favorites") return isFav(p.id);
      if (key === "working") return profileWorking(p);
      if (key === "connected") return p.status === "connected" || p.status === "connecting";
      if (key === "offline") return !profileWorking(p);
      return true;
    }).length;
    return `<button class="menu-item filter-option ${active ? "active" : ""}" data-action="set-filter" data-value="${esc(key)}">
      <span class="filter-check">${active ? '<svg viewBox="0 0 16 16" width="12" height="12" fill="none"><path d="M3.2 8.4l3 3 6.6-7" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>' : ""}</span>
      <span class="filter-label">${esc(t(FILTER_KEYS[key]))}</span>
      <span class="filter-num">${count}</span>
    </button>`;
  }).join("");
}

function closeFilterMenu() {
  const menu = $("#filter-menu");
  if (menu) menu.classList.add("hidden");
  const btn = $("#filter-toggle");
  if (btn) btn.classList.remove("open");
}

/* ---------- Панель деталей ---------- */

function cardInterface(p, noActions) {
  const statusCls = p.status === "connected" ? "ok" : p.status === "error" ? "err" : p.status === "connecting" || p.status === "disconnecting" ? "warn" : "muted";
  const d = p.details || {};
  const rows = [];
  rows.push(`<div class="form-row"><div class="label">${esc(t("field.status"))}</div><div class="value"><span class="status-line ${statusCls}"><span class="status-icon">${statusIcon(p.status)}</span>${esc(statusLabel(p.status))}</span></div></div>`);
  if (p.error) rows.push(`<div class="form-row"><div class="label">${esc(t("field.error"))}</div><div class="value error">${esc(locBackend(p.error))}</div></div>`);
  const hint = (p.awgVersionHint || "").replace(/^AmneziaWG\s*/i, "");
  rows.push(`<div class="form-row"><div class="label">${esc(t("field.engine"))}</div><div class="value">${esc(p.engineLabel)}${hint ? ` <span class="hint">(${esc(hint)})</span>` : ""}</div></div>`);
  rows.push(`<div class="form-row"><div class="label">${esc(t("field.interface"))}</div><div class="value mono">${esc(p.tunnelName)}</div></div>`);
  if (p.engine === "xray") {
    const x = d.xray;
    if (x) {
      rows.push(`<div class="form-row"><div class="label">${esc(t("field.protocol"))}</div><div class="value">${esc(x.protocol || "—")}${x.flow ? ` <span class="hint">flow: ${esc(x.flow)}</span>` : ""}</div></div>`);
      rows.push(`<div class="form-row"><div class="label">${esc(t("field.server"))}</div><div class="value mono">${esc(x.server)}:${esc(x.port)}</div></div>`);
      rows.push(`<div class="form-row"><div class="label">${esc(t("field.transport"))}</div><div class="value">${esc(x.transport || "tcp")}</div></div>`);
      rows.push(`<div class="form-row"><div class="label">${esc(t("field.security"))}</div><div class="value">${esc(x.security || "none")}${x.sni ? ` <span class="hint">SNI: ${esc(x.sni)}</span>` : ""}</div></div>`);
    }
    if (p.socksPort) rows.push(`<div class="form-row"><div class="label">SOCKS5</div><div class="value mono">127.0.0.1:${p.socksPort}</div></div>`);
  } else {
    if (d.publicKey) rows.push(`<div class="form-row"><div class="label">${esc(t("field.publicKey"))}</div><div class="value mono">${esc(d.publicKey)}</div></div>`);
    rows.push(`<div class="form-row"><div class="label">${esc(t("field.addresses"))}</div><div class="value mono">${esc((d.addresses || []).join(", ") || "—")}</div></div>`);
    if (d.listenPort) rows.push(`<div class="form-row"><div class="label">${esc(t("field.port"))}</div><div class="value">${esc(d.listenPort)}</div></div>`);
  }
  if (p.engine !== "xray" && p.endpoints && p.endpoints.length) {
    rows.push(`<div class="form-row"><div class="label">${esc(t("field.server"))}</div><div class="value mono">${esc(p.endpoints.join(", "))}</div></div>`);
  }
  if (p.hostMasks && p.hostMasks.length) {
    rows.push(`<div class="form-row"><div class="label">${esc(t("field.hostMasks"))}</div><div class="value mono">${esc(p.hostMasks.join(", "))}</div></div>`);
  }
  if (p.effectiveRoutes && p.effectiveRoutes.length) {
    rows.push(`<div class="form-row"><div class="label">${esc(t("field.routes"))}</div><div class="value mono">${esc(p.effectiveRoutes.join(", "))}</div></div>`);
  }
  if (p.conflictNotes && p.conflictNotes.length) {
    rows.push(`<div class="form-row"><div class="label">${esc(t("field.conflicts"))}</div><div class="value"><ul class="warn-list">${p.conflictNotes.map((c) => `<li>${esc(locBackend(c))}</li>`).join("")}</ul></div></div>`);
  }
  if (p.warnings && p.warnings.length) {
    rows.push(`<div class="form-row"><div class="label">${esc(t("field.warnings"))}</div><div class="value"><ul class="warn-list">${p.warnings.map((c) => `<li>${esc(locBackend(c))}</li>`).join("")}</ul></div></div>`);
  }
  rows.push(`<div class="form-row"><div class="label">${esc(t("field.priority"))}</div><div class="value">${esc(p.priority)}</div></div>`);
  let btn;
  if (p.status === "connected") {
    btn = `<button class="btn danger" data-action="disconnect" data-value="${esc(p.id)}">${esc(t("common.disconnect"))}</button>`;
  } else if (p.status === "connecting" || p.status === "disconnecting") {
    btn = `<button class="btn" disabled>${esc(p.status === "connecting" ? t("common.connecting") : t("common.disconnecting"))}</button>`;
  } else {
    btn = `<button class="btn primary" data-action="connect" data-value="${esc(p.id)}">${esc(t("common.connect"))}</button>`;
  }
  const actions = noActions ? "" : `<div class="actions-row">${btn}<button class="btn" data-action="edit-selected">${esc(t("common.edit"))}</button></div>`;
  return `<div class="group"><div class="group-title">${esc(t("card.interface"))}</div>${rows.join("")}${actions}</div>`;
}

function profileServer(p) {
  const d = p.details || {};
  if (p.engine === "xray" && d.xray && d.xray.server) return `${d.xray.server}:${d.xray.port || ""}`.replace(/:$/, "");
  if (d.peer && d.peer.endpoint) return d.peer.endpoint;
  if (p.endpoints && p.endpoints.length) return p.endpoints[0];
  return p.summary || "";
}

function profileHost(p) {
  const s = profileServer(p);
  if (!s) return "—";
  if (s.startsWith("[")) {
    const i = s.indexOf("]");
    return i > 0 ? s.slice(0, i + 1) : s;
  }
  const i = s.lastIndexOf(":");
  return i > 0 && s.indexOf(":") === i ? s.slice(0, i) : s;
}

function heroStatusClass(st) {
  if (st === "connected") return "ok";
  if (st === "error") return "err";
  if (st === "connecting" || st === "disconnecting") return "warn";
  return "idle";
}

const MAP_DOTS = [
  [55, 30, 0],
  [61, 36, 0.9],
  [65, 50, 1.8],
  [73, 40, 2.7],
  [78, 56, 3.6],
  [84, 44, 4.5],
  [82, 72, 5.4],
  [54, 58, 6.3],
];

function heroCard(p) {
  const st = p.status || "disconnected";
  const cls = heroStatusClass(st);
  const busy = st === "connecting" || st === "disconnecting";
  const powerLabel = st === "connected" ? t("common.disconnect") : busy ? (st === "connecting" ? t("common.connecting") : t("common.disconnecting")) : t("common.connect");
  const powerAction = st === "connected" ? "disconnect" : "connect";
  const mapDots = MAP_DOTS.map(([x, y, d]) => `<span class="map-dot" style="left:${x}%;top:${y}%;--d:${d}s"><i></i></span>`).join("");
  return `<section class="card hero-card">
    <div class="hero-map" aria-hidden="true">${mapDots}</div>
    <div class="hero-inner">
      <button class="hero-badge hero-power st-${esc(st)} ${busy ? "busy" : ""}" ${busy ? "disabled" : `data-action="${powerAction}" data-value="${esc(p.id)}"`} title="${esc(powerLabel)}" aria-label="${esc(powerLabel)}">
        <span class="power-aura" aria-hidden="true"></span>
        <img src="shield.png" alt="" />
      </button>
      <div class="hero-info">
        <div class="hero-status ${cls}">${esc(statusLabel(st).toUpperCase())}</div>
        <div class="hero-name">${renderWithFlags(p.name)}</div>
        <div class="hero-sub">${esc(profileServer(p))}</div>
        <div class="hero-actions">
          ${(() => {
            const fav = isFav(p.id);
            const favTitle = t(fav ? "list.unfav" : "list.fav");
            return `<button class="icon-ghost fav-hero ${fav ? "on" : ""}" data-action="toggle-fav" data-value="${esc(p.id)}" title="${esc(favTitle)}" aria-label="${esc(favTitle)}">
              <svg viewBox="0 0 20 20" width="16" height="16" fill="${fav ? "currentColor" : "none"}" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"><path d="M10 2.6l2.24 4.54 5.01.73-3.63 3.53.86 5-4.48-2.36-4.48 2.36.86-5L2.75 7.87l5.01-.73L10 2.6Z"/></svg>
            </button>`;
          })()}
          <button class="icon-ghost" data-action="edit-selected" title="${esc(t("common.edit"))}" aria-label="${esc(t("common.edit"))}">
            <svg viewBox="0 0 20 20" width="16" height="16" fill="none"><path d="M12.6 3.9l3.5 3.5-8.6 8.6-4 .5.5-4 8.6-8.6Z" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"/></svg>
          </button>
          <button class="icon-ghost danger-ghost" data-action="delete-selected" title="${esc(t("tip.delete"))}" aria-label="${esc(t("tip.delete"))}">
            <svg viewBox="0 0 20 20" width="16" height="16" fill="none"><path d="M4 6h12M8 6V4.2h4V6M5.6 6l.7 10h7.4l.7-10M8.4 8.8v4.8M11.6 8.8v4.8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>
          </button>
          <button class="icon-ghost" data-action="open-details" title="${esc(t("details.open"))}" aria-label="${esc(t("details.open"))}">
            <svg viewBox="0 0 20 20" width="16" height="16" fill="none"><circle cx="10" cy="10" r="7" stroke="currentColor" stroke-width="1.6"/><path d="M10 9v4.5M10 6.4v.2" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>
          </button>
          <button class="hero-btn outline ping-btn" data-action="ping" data-value="${esc(p.id)}" title="${esc(t("hero.ping"))}">
            <i class="ping-dot" aria-hidden="true"></i>
            <span>${esc(t("hero.ping"))}</span>${p.latencyMs ? `<span class="ping-val">${esc(p.latencyMs)} ms</span>` : ""}
          </button>
        </div>
      </div>
    </div>
  </section>`;
}

function torAvailable() {
  const plan = state && state.plan;
  if (!plan || !plan.fullCover) return false;
  return (plan.rows || []).some((r) => r.prefix === "0.0.0.0/0");
}

function torCard() {
  if (!torAvailable()) return "";
  const enabled = !!state.torEnabled;
  const active = !!state.torActive;
  const ready = !!state.torReady;
  const addr = state.torAddr || "127.0.0.1:19050";
  let status, body;
  if (!enabled) {
    status = `<span class="tor-status">${esc(t("tor.off"))}</span>`;
    body = `<div class="hint">${esc(t("tor.offHint"))}</div>`;
  } else if (!active && state.torError) {
    status = `<span class="tor-status err">${esc(t("tor.error"))}</span>`;
    body = `<div class="hint err">${esc(locBackend(state.torError))}</div>`;
  } else if (!active) {
    status = `<span class="tor-status">${esc(t("tor.waitVpn"))}</span>`;
    body = `<div class="hint">${esc(t("tor.waitVpnHint"))}</div>`;
  } else if (!ready) {
    status = `<span class="tor-status"><i class="live-dot on"></i>${esc(t("tor.starting"))}</span>`;
    body = `<div class="hint">${esc(t("tor.startingHint"))}</div>`;
  } else {
    status = `<span class="tor-status on"><i class="live-dot on"></i>${esc(t("tor.active"))}</span>`;
    const tunErr = state.torTunError ? `<div class="hint err">${esc(locBackend(state.torTunError))}</div>` : "";
    const chains = (state.torCircuits || []).map((c) => {
      const hops = (c.hops || []).map((h) => `<span class="tor-hop" title="${esc(h.ip)}">${h.country ? flagImg(h.country, "flag-tor") : ""}${esc(h.name || h.ip)}</span>`).join(`<span class="tor-arrow">→</span>`);
      return `<div class="tor-chain"><span class="tor-chain-num">#${esc(c.id)}</span><span class="tor-chain-hops">${hops}</span></div>`;
    }).join("");
    body = `${tunErr}<div class="tor-row"><span>${esc(t("tor.socks"))}</span><span class="tor-addr"><b class="mono">${esc(addr)}</b><button class="btn small ghost" data-action="copy-tor-addr">${esc(t("tor.copy"))}</button></span></div>
      <div class="hint">${esc(t("tor.hint", { addr }))}</div>
      <div class="tor-chains-head">
        <span class="eyebrow">${esc(t("tor.chains"))}</span>
        <button class="btn small ghost" data-action="refresh-tor">${esc(t("tor.refreshChains"))}</button>
      </div>
      <div class="tor-chains">${chains || `<div class="hint">${esc(t("tor.noChains"))}</div>`}</div>`;
  }
  return `<section class="card tor-card">
    <div class="tor-head">
      <span class="eyebrow">${esc(t("tor.title"))}</span>
      ${status}
      <button class="tor-toggle ${enabled ? "on" : ""}" data-action="toggle-tor" role="switch" aria-checked="${enabled ? "true" : "false"}" title="${esc(t(enabled ? "tor.toggleOff" : "tor.toggleOn"))}" aria-label="${esc(t(enabled ? "tor.toggleOff" : "tor.toggleOn"))}"><span class="tor-knob"></span></button>
    </div>
    <div class="tor-body">${body}</div>
  </section>`;
}

function alertsCard(p) {
  const items = [];
  if (p.error) items.push(`<li class="err">${esc(locBackend(p.error))}</li>`);
  for (const c of p.conflictNotes || []) items.push(`<li class="warn">${esc(locBackend(c))}</li>`);
  for (const c of p.warnings || []) items.push(`<li class="warn">${esc(locBackend(c))}</li>`);
  if (!items.length) return "";
  return `<div class="alerts">${items.join("")}</div>`;
}

function speedCard(p) {
  return `<section class="card speed-card">
    <div class="card-head">
      <div class="speed-head-left">
        <span class="eyebrow">${esc(t("card.speed"))}</span>
        <span class="chart-legend"><span class="legend-item"><i class="legend-dot rx"></i>${esc(t("speed.rx"))}</span><span class="legend-item"><i class="legend-dot tx"></i>${esc(t("speed.tx"))}</span></span>
      </div>
      <div class="speed-head-right">
        <button class="btn small ghost speedtest-open" data-action="open-speedtest">${esc(t("speedTest.title"))}</button>
        <span class="live"><i class="live-dot ${p.status === "connected" ? "on" : ""}"></i>${esc(t("speed.live"))}</span>
      </div>
    </div>
    <div class="speed-body">
      <div class="speed-y" id="speed-ylabels"></div>
      <div class="speed-plot"><canvas id="speed-canvas"></canvas><div id="chart-tip" class="chart-tip hidden"></div></div>
    </div>
  </section>`;
}

function fmtMbps(bps) {
  const v = Math.max(0, Number(bps) || 0) / 1e6;
  return v.toFixed(1);
}

function fmtUptime(sec) {
  const n = Math.max(0, Math.floor(sec || 0));
  const p = (x) => String(x).padStart(2, "0");
  return `${p(Math.floor(n / 3600))}:${p(Math.floor((n % 3600) / 60))}:${p(n % 60)}`;
}

function statsRow(p) {
  const proto = p.engineLabel || "";
  return `<div class="stats-row">
    <div class="card stat-card">
      <span class="stat-ico"><svg viewBox="0 0 20 20" width="20" height="20" fill="none"><path d="M10 3v13M5 11l5 5 5-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
      <div class="stat-body">
        <div class="eyebrow">${esc(t("speed.download"))}</div>
        <div class="stat-value"><b id="stat-download">${esc(fmtMbps(p.rxRateBps))}</b> <span>${esc(t("speed.mbps"))}</span></div>
      </div>
    </div>
    <div class="card stat-card">
      <span class="stat-ico"><svg viewBox="0 0 20 20" width="20" height="20" fill="none"><path d="M10 17V4M5 9l5-5 5 5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
      <div class="stat-body">
        <div class="eyebrow">${esc(t("speed.upload"))}</div>
        <div class="stat-value"><b id="stat-upload">${esc(fmtMbps(p.txRateBps))}</b> <span>${esc(t("speed.mbps"))}</span></div>
      </div>
    </div>
    <div class="card conn-card">
      <div class="eyebrow">${esc(t("conn.title"))}</div>
      <div class="conn-rows">
        <div class="conn-row"><span>${esc(t("conn.protocol"))}</span><b class="conn-proto"><img src="shield.png" alt="" />${esc(proto)}</b></div>
        <div class="conn-row"><span>${esc(t("conn.ip"))}</span><b class="mono">${esc(profileHost(p))}</b></div>
        <div class="conn-row"><span>${esc(t("conn.connected"))}</span><b id="conn-uptime" class="mono">${esc(fmtUptime(p.status === "connected" ? p.uptimeSec : 0))}</b></div>
      </div>
    </div>
  </div>`;
}

function featuresRow() {
  const items = [
    ["secure", `<path d="M10 2.5l6 2.2v4.6c0 4-2.4 6.7-6 8-3.6-1.3-6-4-6-8V4.7l6-2.2Z" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"/><path d="M7.3 9.8l1.9 1.9 3.5-3.7" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>`],
    ["limits", `<path d="M4 14a7 7 0 1 1 12 0" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/><path d="M10 11l3.5-4" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/><circle cx="10" cy="11" r="1.3" fill="currentColor"/>`],
    ["global", `<circle cx="10" cy="10" r="7" stroke="currentColor" stroke-width="1.6"/><path d="M3 10h14M10 3c2.2 2 3.2 4.3 3.2 7s-1 5-3.2 7c-2.2-2-3.2-4.3-3.2-7s1-5 3.2-7Z" stroke="currentColor" stroke-width="1.4"/>`],
    ["nologs", `<rect x="4.5" y="8.5" width="11" height="8" rx="1.8" stroke="currentColor" stroke-width="1.6"/><path d="M7 8.5V6.8a3 3 0 0 1 6 0v1.7" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/>`],
  ];
  return `<div class="features-row">${items.map(([k, ico]) => `<div class="card feature-card">
    <span class="feature-ico"><svg viewBox="0 0 20 20" width="22" height="22" fill="none">${ico}</svg></span>
    <div><div class="feature-title">${esc(t("feature." + k))}</div><div class="feature-sub">${esc(t("feature." + k + "Sub"))}</div></div>
  </div>`).join("")}</div>`;
}

function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

function niceMaxMbps(maxBps) {
  const need = (maxBps / 1e6) * 1.15;
  for (const step of [10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000]) {
    if (need <= step) return step;
  }
  return Math.ceil(need / 1000) * 1000;
}

function fmtAxis(v) {
  return Number.isInteger(v) ? String(v) : v.toFixed(1);
}

let chartRaf = 0;
let chartKey = "";
let chartLast = [];
let chartLastTx = [];
let chartYKey = "";
let chartHover = -1;
let chartSeries = null;

function paintChart(ctx, w, h, rxVals, txVals, maxMbps, style, empty, hoverIdx) {
  const { accent, rgb, grid, padTop, padBottom, padX, tx } = style;
  const baseY = h - padBottom;
  ctx.clearRect(0, 0, w, h);
  ctx.lineWidth = 1;
  ctx.strokeStyle = grid;
  for (let i = 0; i <= 4; i++) {
    const y = Math.round(padTop + ((h - padTop - padBottom) * i) / 4) + 0.5;
    ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y); ctx.stroke();
  }
  for (let i = 1; i < 8; i++) {
    const x = Math.round((w * i) / 8) + 0.5;
    ctx.globalAlpha = 0.55;
    ctx.beginPath(); ctx.moveTo(x, padTop); ctx.lineTo(x, baseY); ctx.stroke();
    ctx.globalAlpha = 1;
  }
  if (empty || !rxVals.length) {
    ctx.fillStyle = style.faint;
    ctx.font = "12px 'Segoe UI', Inter, Arial, sans-serif";
    ctx.textAlign = "center";
    ctx.fillText(style.emptyText, w / 2, h / 2);
    ctx.textAlign = "left";
    return;
  }
  const yFor = (v) => padTop + (1 - Math.min(1, v / (maxMbps * 1e6))) * (h - padTop - padBottom);
  const step = (w - padX * 2) / Math.max(1, rxVals.length - 1);
  const buildPts = (vals) => vals.map((v, i) => ({ x: padX + i * step, y: yFor(v) }));
  const trace = (pts) => {
    ctx.moveTo(pts[0].x, pts[0].y);
    for (let i = 1; i < pts.length - 1; i++) {
      const xc = (pts[i].x + pts[i + 1].x) / 2;
      const yc = (pts[i].y + pts[i + 1].y) / 2;
      ctx.quadraticCurveTo(pts[i].x, pts[i].y, xc, yc);
    }
    const last = pts[pts.length - 1];
    ctx.lineTo(last.x, last.y);
  };

  // Отдача (upload) — второй линией, чуть приглушённее.
  if (txVals && txVals.length) {
    const ptsTx = buildPts(txVals);
    ctx.save();
    ctx.beginPath();
    trace(ptsTx);
    ctx.strokeStyle = tx;
    ctx.lineWidth = 1.7;
    ctx.lineJoin = "round";
    ctx.lineCap = "round";
    ctx.globalAlpha = 0.9;
    ctx.stroke();
    ctx.restore();
  }

  const pts = buildPts(rxVals);
  const grad = ctx.createLinearGradient(0, padTop, 0, baseY);
  grad.addColorStop(0, `rgba(${rgb}, 0.40)`);
  grad.addColorStop(0.55, `rgba(${rgb}, 0.14)`);
  grad.addColorStop(1, `rgba(${rgb}, 0)`);
  ctx.beginPath();
  trace(pts);
  ctx.lineTo(pts[pts.length - 1].x, baseY);
  ctx.lineTo(pts[0].x, baseY);
  ctx.closePath();
  ctx.fillStyle = grad;
  ctx.fill();
  ctx.save();
  ctx.beginPath();
  trace(pts);
  ctx.strokeStyle = accent;
  ctx.lineWidth = 2;
  ctx.lineJoin = "round";
  ctx.lineCap = "round";
  ctx.shadowColor = accent;
  ctx.shadowBlur = 12;
  ctx.stroke();
  ctx.restore();

  if (typeof hoverIdx === "number" && hoverIdx >= 0 && hoverIdx < rxVals.length) {
    const hx = padX + hoverIdx * step;
    ctx.save();
    ctx.strokeStyle = style.faint;
    ctx.globalAlpha = 0.55;
    ctx.setLineDash([3, 3]);
    ctx.beginPath();
    ctx.moveTo(hx, padTop);
    ctx.lineTo(hx, baseY);
    ctx.stroke();
    ctx.restore();
    const drawDot = (v, color, glow) => {
      ctx.save();
      ctx.beginPath();
      ctx.arc(hx, yFor(v), 4.5, 0, Math.PI * 2);
      ctx.fillStyle = color;
      if (glow) { ctx.shadowColor = color; ctx.shadowBlur = 10; }
      ctx.fill();
      ctx.beginPath();
      ctx.arc(hx, yFor(v), 2, 0, Math.PI * 2);
      ctx.fillStyle = "#fff";
      ctx.fill();
      ctx.restore();
    };
    if (txVals && txVals.length && typeof txVals[hoverIdx] === "number") drawDot(txVals[hoverIdx], tx, false);
    drawDot(rxVals[hoverIdx], accent, true);
  }
}

function rememberChart(rxVals, txVals, hist, maxMbps, w, h, style) {
  chartSeries = {
    vals: rxVals.slice(), txVals: (txVals || []).slice(), hist: hist || [], maxMbps, w, h,
    padTop: style.padTop, padBottom: style.padBottom, padX: style.padX, style,
  };
  updateChartTooltip();
}

function repaintChartSeries() {
  const canvas = $("#speed-canvas");
  if (!canvas || !chartSeries) return;
  const ctx = canvas.getContext("2d");
  const dpr = window.devicePixelRatio || 1;
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  paintChart(ctx, chartSeries.w, chartSeries.h, chartSeries.vals, chartSeries.txVals, chartSeries.maxMbps, chartSeries.style, false, chartHover);
}

function updateChartTooltip() {
  const tip = $("#chart-tip");
  if (!tip) return;
  if (!chartSeries || chartHover < 0 || chartHover >= chartSeries.hist.length) {
    tip.classList.add("hidden");
    return;
  }
  const pt = chartSeries.hist[chartHover];
  const sec = (chartSeries.hist.length - 1 - chartHover) * 2;
  tip.innerHTML = `<div class="chart-tip-row"><span class="tip-rx">${esc(t("speed.download"))}</span><b>${esc(fmtMbps(pt[0]))} ${esc(t("speed.mbps"))}</b></div>
    <div class="chart-tip-row"><span class="tip-tx">${esc(t("speed.upload"))}</span><b>${esc(fmtMbps(pt[1]))} ${esc(t("speed.mbps"))}</b></div>
    <div class="chart-tip-time">${esc(t("chart.ago", { s: sec }))}</div>`;
  tip.classList.remove("hidden");
}

function onChartMove(ev) {
  const canvas = $("#speed-canvas");
  const tip = $("#chart-tip");
  if (!canvas || !chartSeries || !chartSeries.vals.length) return;
  const rect = canvas.getBoundingClientRect();
  const x = ev.clientX - rect.left;
  const padX = chartSeries.padX;
  const innerW = Math.max(1, chartSeries.w - padX * 2);
  const step = innerW / Math.max(1, chartSeries.vals.length - 1);
  let idx = Math.round((x - padX) / step);
  idx = Math.max(0, Math.min(chartSeries.vals.length - 1, idx));
  chartHover = idx;
  updateChartTooltip();
  if (tip && tip.parentElement) {
    const plot = tip.parentElement.getBoundingClientRect();
    const px = ev.clientX - plot.left;
    const py = ev.clientY - plot.top;
    const tw = tip.offsetWidth || 150;
    const th = tip.offsetHeight || 68;
    tip.style.left = Math.max(6, Math.min(plot.width - tw - 6, px + 12)) + "px";
    tip.style.top = Math.max(6, Math.min(plot.height - th - 6, py - th - 10)) + "px";
  }
  repaintChartSeries();
}

function drawSpeedChart(p) {
  const canvas = $("#speed-canvas");
  const ybox = $("#speed-ylabels");
  if (!canvas || !canvas.clientWidth || !canvas.clientHeight) return;
  const dpr = window.devicePixelRatio || 1;
  const w = canvas.clientWidth || 400, h = canvas.clientHeight || 130;
  if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
    canvas.width = Math.round(w * dpr);
    canvas.height = Math.round(h * dpr);
  }
  const ctx = canvas.getContext("2d");
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

  const hist = (p && p.trafficHistory) || [];
  let maxData = 10;
  for (const pt of hist) {
    if (pt[0] > maxData) maxData = pt[0];
    if (pt[1] > maxData) maxData = pt[1];
  }
  maxData = Math.max(maxData, (p && p.rxRateBps) || 0, (p && p.txRateBps) || 0);
  const maxMbps = niceMaxMbps(maxData);
  const unit = t("speed.mbps");
  const yKey = maxMbps + "|" + unit;
  if (ybox && yKey !== chartYKey) {
    chartYKey = yKey;
    ybox.innerHTML = [1, 0.75, 0.5, 0.25, 0].map((f) => `<span>${esc(fmtAxis(maxMbps * f))} ${esc(unit)}</span>`).join("");
  }

  const style = {
    accent: cssVar("--accent") || "#e11d2d",
    rgb: cssVar("--accent-rgb") || "225, 29, 45",
    tx: cssVar("--chart-tx") || "#8b9099",
    grid: cssVar("--chart-grid") || "#1b1d21",
    faint: cssVar("--chart-faint") || "#7b818b",
    padTop: 8, padBottom: 8, padX: 4,
    emptyText: t("chart.empty"),
  };
  const rx = hist.map((pt) => pt[0]);
  const tx = hist.map((pt) => pt[1]);
  const same = chartKey === p.id && chartLast.length === rx.length && chartLastTx.length === tx.length
    && rx.every((v, i) => Math.abs(v - chartLast[i]) < 1)
    && tx.every((v, i) => Math.abs(v - chartLastTx[i]) < 1);
  if (same && !chartRaf) return;
  if (!rx.length) {
    if (chartRaf) { cancelAnimationFrame(chartRaf); chartRaf = 0; }
    chartSeries = null;
    chartHover = -1;
    updateChartTooltip();
    paintChart(ctx, w, h, [], [], maxMbps, style, true);
    chartKey = p.id; chartLast = []; chartLastTx = [];
    return;
  }
  if (chartRaf) { cancelAnimationFrame(chartRaf); chartRaf = 0; }
  const canAnimate = chartKey === p.id && chartLast.length === rx.length && chartLastTx.length === tx.length && rx.length > 1;
  if (canAnimate) {
    const fromRx = chartLast.slice(), toRx = rx.slice();
    const fromTx = chartLastTx.slice(), toTx = tx.slice();
    const start = performance.now();
    const dur = 420;
    const step = (now) => {
      const t = Math.min(1, (now - start) / dur);
      const e = 1 - Math.pow(1 - t, 3);
      const curRx = toRx.map((v, i) => fromRx[i] + (v - fromRx[i]) * e);
      const curTx = toTx.map((v, i) => fromTx[i] + (v - fromTx[i]) * e);
      if ($("#speed-canvas") === canvas) {
        rememberChart(curRx, curTx, hist, maxMbps, w, h, style);
        paintChart(ctx, w, h, curRx, curTx, maxMbps, style, false, chartHover);
      }
      if (t < 1) {
        chartRaf = requestAnimationFrame(step);
      } else {
        chartRaf = 0;
        chartLast = toRx;
        chartLastTx = toTx;
        chartKey = p.id;
      }
    };
    chartRaf = requestAnimationFrame(step);
    return;
  }
  rememberChart(rx, tx, hist, maxMbps, w, h, style);
  paintChart(ctx, w, h, rx, tx, maxMbps, style, false, chartHover);
  chartLast = rx;
  chartLastTx = tx;
  chartKey = p.id;
}

let lastDetailsId = null;
let lastDetailsSig = "";
let uptimeBase = null;

function detailsSignature(p) {
  return JSON.stringify({
    id: p.id, name: p.name, status: p.status, engine: p.engine, engineLabel: p.engineLabel,
    priority: p.priority, summary: p.summary, error: p.error, conflictNotes: p.conflictNotes,
    warnings: p.warnings, details: p.details, hostMasks: p.hostMasks, effectiveRoutes: p.effectiveRoutes,
    endpoints: p.endpoints, socksPort: p.socksPort, tunnelName: p.tunnelName, awgVersionHint: p.awgVersionHint,
    latencyMs: p.latencyMs || 0,
    torAvailable: torAvailable(), torEnabled: !!state.torEnabled, torActive: !!state.torActive, torReady: !!state.torReady,
    torAddr: state.torAddr || "", torError: state.torError || "", torTunError: state.torTunError || "", torTransparent: !!state.torTransparent,
    torCircuits: (state.torCircuits || []).map((c) => c.id + ":" + (c.hops || []).map((h) => h.name + "/" + h.ip).join("-")).join("|"),
    theme: prefs.theme, lang: uiLang,
  });
}

function renderDetails() {
  const panel = $("#details-panel");
  if (!state) return;
  const p = (state.profiles || []).find((x) => x.id === state.selectedId);
  if (!p) {
    lastDetailsId = null;
    lastDetailsSig = "";
    uptimeBase = null;
    panel.innerHTML = `<div class="empty-card"><div class="empty-hint">${esc(t("details.empty"))}</div></div>`;
    return;
  }
  uptimeBase = p.status === "connected" ? { sec: p.uptimeSec || 0, at: Date.now() } : null;
  const sig = detailsSignature(p);
  if (sig === lastDetailsSig) {
    // Меняются только трафик/скорость — обновляем значения без пересборки DOM.
    const dl = $("#stat-download"), ul = $("#stat-upload");
    if (dl) dl.textContent = fmtMbps(p.rxRateBps);
    if (ul) ul.textContent = fmtMbps(p.txRateBps);
    requestAnimationFrame(() => drawSpeedChart(p));
    return;
  }
  const prevScroll = p.id === lastDetailsId ? panel.scrollTop : 0;
  lastDetailsId = p.id;
  lastDetailsSig = sig;
  if (chartRaf) { cancelAnimationFrame(chartRaf); chartRaf = 0; }
  chartKey = "";
  chartLast = [];
  chartLastTx = [];
  chartYKey = "";
  chartHover = -1;
  chartSeries = null;
  panel.innerHTML = heroCard(p) + torCard() + alertsCard(p) + speedCard(p) + statsRow(p) + featuresRow();
  panel.scrollTop = prevScroll;
  requestAnimationFrame(() => drawSpeedChart(p));
}

/* ---------- Журнал ---------- */

let lastLogsKey = "";
let lastLogCount = 0;
let lastLogLast = "";

const logLineHtml = (l) => `<div class="log-line ${esc(l.level)}"><span class="t">[${esc(l.time)}]</span> <span class="lv">${esc(String(l.level).toUpperCase())}</span> <span class="msg">${esc(l.text)}</span></div>`;

function renderLogs() {
  if (!state) return;
  const el = $("#log-list");
  const auto = $("#logs-autoscroll");
  const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
  const logs = state.logs || [];
  const last = logs.length ? logs[logs.length - 1] : null;
  const key = logs.length + "|" + (last ? last.time + "|" + last.level + "|" + last.text : "");
  if (key === lastLogsKey) return;
  const prev = lastLogCount > 0 && lastLogCount <= logs.length ? logs[lastLogCount - 1] : null;
  const appendOnly = prev && lastLogCount < logs.length && (prev.time + "|" + prev.level + "|" + prev.text) === lastLogLast;
  if (appendOnly) {
    const frag = document.createDocumentFragment();
    const tpl = document.createElement("template");
    for (let i = lastLogCount; i < logs.length; i++) {
      tpl.innerHTML = logLineHtml(logs[i]);
      frag.appendChild(tpl.content.firstChild);
    }
    el.appendChild(frag);
  } else {
    el.innerHTML = logs.map(logLineHtml).join("");
  }
  lastLogsKey = key;
  lastLogCount = logs.length;
  lastLogLast = last ? last.time + "|" + last.level + "|" + last.text : "";
  if ((!auto || auto.checked) || nearBottom) el.scrollTop = el.scrollHeight;
}

/* ---------- Модальные окна ---------- */

function hideEmojiPop() {
  const pop = $("#emoji-pop");
  if (pop) pop.classList.add("hidden");
}

function closeAddMenu() {
  const menu = $("#add-menu");
  if (menu) menu.classList.add("hidden");
  const b = document.querySelector('[data-action="toggle-add-menu"]');
  if (b) b.classList.remove("open");
}

function openModal(m) {
  modal = m;
  if (m.type === "settings") m.origPrefs = { ...prefs };
  hideEmojiPop();
  closeAddMenu();
  closeFilterMenu();
  renderModal(true);
}

function closeModal() {
  // Настройки интерфейса применяются предпросмотром, поэтому закрытие без
  // «Сохранить» возвращает прежние язык/тему/цвет.
  if (modal && modal.type === "settings" && modal.origPrefs) {
    const op = modal.origPrefs;
    if (op.language !== prefs.language || op.theme !== prefs.theme || op.accent !== prefs.accent) {
      prefs = { ...op };
      applyPrefs();
      savePrefs();
      applyStaticI18n();
      renderList();
      renderDetails();
      renderLogs();
    }
  }
  modal = null;
  hideEmojiPop();
  const root = $("#modal-root");
  root.classList.add("hidden");
  root.innerHTML = "";
}

function modalShell(title, body, foot, cls) {
  return `<div class="modal ${cls || ""}">
    <div class="modal-head"><div class="modal-title">${esc(title)}</div><button class="modal-close" data-action="modal-close" title="${esc(t("modal.close"))}"><svg viewBox="0 0 16 16" width="14" height="14"><path d="M3 3 L13 13 M13 3 L3 13" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg></button></div>
    <div class="modal-body">${body}</div>
    ${foot ? `<div class="modal-foot">${foot}</div>` : ""}
  </div>`;
}

function renderModal(force) {
  const root = $("#modal-root");
  if (!modal) { closeModal(); return; }
  if (!force && modal.type === "editor") return;
  if (!force && modal.type === "speedtest" && root.querySelector(".speedtest")) {
    updateSpeedtestModal();
    return;
  }
  if (!force && modal.type === "app-update" && root.querySelector(".app-update-box")) {
    updateAppUpdateModal();
    return;
  }
  const ae = document.activeElement;
  if (!force && ae && root.contains(ae)) return;
  if (force) hideEmojiPop();
  let html = "";
  switch (modal.type) {
    case "editor": html = renderEditorModal(); break;
    case "subscription-add": html = renderSubAddModal(); break;
    case "subscriptions": html = renderSubscriptionsModal(); break;
    case "routes": html = renderRoutesModal(); break;
    case "settings": html = renderSettingsModal(); break;
    case "confirm": html = renderConfirmModal(); break;
    case "details": html = renderDetailsModal(); break;
    case "speedtest": html = renderSpeedtestModal(); break;
    case "app-update": html = renderAppUpdateModal(); break;
  }
  const oldBody = root.querySelector(".modal-body");
  const prevBodyScroll = oldBody ? oldBody.scrollTop : 0;
  root.innerHTML = html;
  root.classList.remove("hidden");
  if (!force) {
    const m = root.querySelector(".modal");
    if (m) m.style.animation = "none";
  }
  const newBody = root.querySelector(".modal-body");
  if (newBody && !force && prevBodyScroll) newBody.scrollTop = prevBodyScroll;
  if (modal.type === "editor") {
    requestAnimationFrame(() => {
      updateEditorHighlight();
      const ta = $("#editor-ta");
      if (ta && force && modal.fresh) { ta.focus(); ta.selectionStart = ta.selectionEnd = 0; modal.fresh = false; }
    });
  }
}

/* --- редактор --- */

function renderEditorModal() {
  const m = modal;
  const f = m.form;
  const engineOpts = [
    ["auto", t("editor.engineAuto")],
    ["wireguard", "WireGuard"],
    ["amneziawg", "AmneziaWG 3.1"],
    ["xray", t("editor.engineXray")],
  ].map(([v, label]) => `<option value="${v}" ${f.engine === v ? "selected" : ""}>${esc(label)}</option>`).join("");
  const pv = m.preview;
  let previewHtml = `<span class="hint">${esc(t("editor.hint"))}</span>`;
  if (pv) {
    if (pv.ok) {
      previewHtml = `<div class="ok">${esc(t("editor.valid"))}${pv.engine ? ` (${esc(pv.engine)})` : ""}</div><div class="mono">${esc(pv.summary || "")}</div>${(pv.warnings || []).length ? `<ul class="warn-list">${pv.warnings.map((w) => `<li>${esc(locBackend(w))}</li>`).join("")}</ul>` : ""}`;
    } else {
      previewHtml = `<div class="bad">✗ ${esc(locBackend(pv.error) || t("editor.parseError"))}</div>`;
    }
  }
  const body = `
    <div class="editor-meta">
      <div class="meta-field"><label>${esc(t("editor.name"))}</label>
        <div class="name-field">
          <input type="text" data-field="name" value="${esc(f.name)}" placeholder="${esc(t("editor.namePh"))}">
          <button type="button" class="emoji-btn" data-action="emoji-picker" title="${esc(t("editor.emojiTitle"))}" aria-label="${esc(t("editor.emojiTitle"))}">🙂</button>
        </div>
      </div>
      <div class="meta-field"><label>${esc(t("field.engine"))}</label><select data-field="engine">${engineOpts}</select></div>
      <div class="meta-field"><label>${esc(t("field.priority"))}</label><input type="text" data-field="priority" value="${esc(f.priority)}" inputmode="numeric" title="${esc(t("editor.priorityTitle"))}"></div>
    </div>
    <div class="field-row"><div class="flabel">${esc(t("editor.config"))}</div><div class="fcontrol">
      <div class="editor-wrap">
        <pre class="editor-hl" aria-hidden="true"><code id="editor-hl"></code></pre>
        <textarea id="editor-ta" class="editor-input" spellcheck="false" data-field="raw" placeholder="${esc(t("editor.rawPh"))}">${esc(f.raw)}</textarea>
      </div>
    </div></div>
    <div class="field-row"><div class="flabel">${esc(t("field.routes"))}</div><div class="fcontrol"><input type="text" data-field="routeOverride" value="${esc(f.routeOverride)}" placeholder="${esc(t("editor.routesPh"))}" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">${esc(t("field.hostMasks"))}</div><div class="fcontrol"><input type="text" data-field="hostMasks" value="${esc(f.hostMasks)}" placeholder="${esc(t("editor.hostMasksPh"))}" style="width:100%"><div class="hint" style="margin-top:3px">${esc(t("editor.hostMasksHint"))}</div></div></div>
    <div class="field-row"><div class="flabel">${esc(t("editor.dns"))}</div><div class="fcontrol"><input type="text" data-field="dnsOverride" value="${esc(f.dnsOverride)}" placeholder="${esc(t("editor.dnsPh"))}" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">${esc(t("editor.dnsDomains"))}</div><div class="fcontrol"><input type="text" data-field="dnsDomains" value="${esc(f.dnsDomains)}" placeholder="${esc(t("editor.dnsDomainsPh"))}" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">${esc(t("editor.check"))}</div><div class="fcontrol"><div class="preview-box" id="editor-preview">${previewHtml}</div></div></div>
  `;
  const foot = `<button class="btn" data-action="modal-close">${esc(t("common.cancel"))}</button><button class="btn primary" data-action="editor-save">${esc(t("common.save"))}</button>`;
  return modalShell(m.mode === "edit" ? t("editor.editTitle") : t("editor.newTitle"), body, foot, "wide");
}

const EMOJIS = [
  "🚀", "🛡️", "🔒", "🔑", "🌍", "🌎", "🌏", "🗺️",
  "🌐", "📍", "🧭", "🛰️", "📡", "🏠", "🏢", "💻",
  "📱", "🎮", "🎵", "🎬", "📚", "🛒", "💬", "✈️",
  "🚗", "🚆", "⚓", "⚡", "🔥", "❄️", "⭐", "🌙",
  "☀️", "☁️", "🌈", "🦊", "🐧", "🐉", "👻", "🤖",
  "🧅", "💎", "🧪", "⚙️", "🎯", "🏆", "🔔", "📌",
  "✅", "❌", "⚠️", "💼", "🎓", "🏳️", "🏴", "🛡️",
];

function showEmojiPicker(btn) {
  const pop = $("#emoji-pop");
  if (!pop) return;
  if (!pop.classList.contains("hidden")) { hideEmojiPop(); return; }
  pop.innerHTML = EMOJIS.map((e) => `<button type="button" data-emoji="${e}">${e}</button>`).join("");
  pop.classList.remove("hidden");
  const r = btn.getBoundingClientRect();
  const w = 240, h = 204;
  pop.style.left = Math.max(8, Math.min(r.left, window.innerWidth - w - 8)) + "px";
  pop.style.top = Math.max(8, Math.min(r.bottom + 4, window.innerHeight - h - 8)) + "px";
}

function insertEmoji(emoji) {
  if (!modal || modal.type !== "editor") return;
  const input = document.querySelector('input[data-field="name"]');
  let value = modal.form.name || "";
  let pos = value.length;
  if (input) {
    pos = input.selectionStart ?? value.length;
    value = input.value;
  }
  const next = value.slice(0, pos) + emoji + value.slice(pos);
  modal.form.name = next;
  if (input) {
    input.value = next;
    input.focus();
    const caret = pos + emoji.length;
    try { input.setSelectionRange(caret, caret); } catch (e) { /* поле не в фокусе */ }
  }
  hideEmojiPop();
}

function requestPreview() {
  if (!modal || modal.type !== "editor") return;
  clearTimeout(previewTimer);
  previewTimer = setTimeout(async () => {
    if (!modal || modal.type !== "editor") return;
    const f = modal.form;
    try {
      const res = await call("PreviewProfile", f.engine, f.raw);
      const data = typeof res === "string" ? JSON.parse(res) : res;
      if (modal && modal.type === "editor") {
        modal.preview = data;
        const el = $("#editor-preview");
        if (el) {
          if (data.ok) {
            el.innerHTML = `<div class="ok">${esc(t("editor.valid"))}${data.engine ? ` (${esc(data.engine)})` : ""}</div><div class="mono">${esc(data.summary || "")}</div>${(data.warnings || []).length ? `<ul class="warn-list">${data.warnings.map((w) => `<li>${esc(locBackend(w))}</li>`).join("")}</ul>` : ""}`;
          } else {
            el.innerHTML = `<div class="bad">✗ ${esc(locBackend(data.error) || t("editor.parseError"))}</div>`;
          }
        }
      }
    } catch (e) {
      // игнорируем сетевые ошибки предпросмотра
    }
  }, 300);
}

/* --- подписки --- */

function renderSubAddModal() {
  const f = modal.form;
  const body = `
    <div class="field-row"><div class="flabel">${esc(t("sub.url"))}</div><div class="fcontrol"><input type="text" data-field="url" value="${esc(f.url)}" placeholder="${esc(t("sub.urlPh"))}" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">${esc(t("sub.name"))}</div><div class="fcontrol"><input type="text" data-field="name" value="${esc(f.name)}" placeholder="${esc(t("sub.namePh"))}" style="width:min(300px,100%)"></div></div>
    <div class="hint">${esc(t("sub.formatHint"))}</div>
  `;
  const foot = `<button class="btn" data-action="modal-close">${esc(t("common.cancel"))}</button><button class="btn primary" data-action="sub-add">${esc(t("sub.add"))}</button>`;
  return modalShell(t("sub.addTitle"), body, foot, "medium");
}

function renderSubscriptionsModal() {
  const f = modal.form;
  const subs = state.subscriptions || [];
  const profiles = state.profiles || [];
  let items = "";
  for (const sub of subs) {
    const members = profiles.filter((p) => p.subscriptionId === sub.id);
    const memberRows = members.map((p) => {
      const isSel = p.id === state.selectedId;
      const act = p.status === "connected"
        ? `<button class="btn small danger" data-action="sub-member-disconnect" data-value="${esc(p.id)}">${esc(t("common.disconnect"))}</button>`
        : `<button class="btn small primary" data-action="sub-member-connect" data-value="${esc(p.id)}" ${p.status === "connecting" ? "disabled" : ""}>${p.status === "connecting" ? "…" : esc(t("common.connect"))}</button>`;
      return `<div class="member-row ${isSel ? "selected" : ""}">
        <span class="status-icon">${statusIcon(p.status)}</span>
        <div class="member-info"><div class="member-name">${renderWithFlags(p.name)}</div><div class="member-ep">${esc(p.summary || "")}</div></div>
        <button class="btn small" data-action="sub-member-select" data-value="${esc(p.id)}">${esc(t("sub.select"))}</button>
        ${act}
      </div>`;
    }).join("");
    items += `<div class="sub-item">
      <div class="sub-head">
        <span class="sub-name">${esc(sub.name)}</span>
        <span class="badge">${esc(t("sub.serversCount", { n: sub.count }))}</span>
        ${sub.fetching ? `<span class="hint">${esc(t("sub.updating"))}</span>` : ""}
      </div>
      <div class="sub-meta">${esc(sub.url)}</div>
      <div class="sub-meta">${esc(t("sub.updated", { time: formatTime(sub.lastUpdated) }))}</div>
      ${sub.lastError ? `<div class="sub-error">${esc(locBackend(sub.lastError))}</div>` : ""}
      ${members.length ? `<div class="sub-members">${memberRows}</div>` : `<div class="hint" style="margin-top:6px">${esc(t("sub.notLoaded"))}</div>`}
      <div class="sub-actions">
        <button class="btn small" data-action="sub-refresh" data-value="${esc(sub.id)}" ${sub.fetching ? "disabled" : ""}>${esc(t("common.refresh"))}</button>
        <label class="check-label"><input type="checkbox" data-action="sub-auto" data-value="${esc(sub.id)}" ${sub.autoUpdate ? "checked" : ""}> ${esc(t("sub.auto"))}</label>
        <button class="btn small danger" data-action="sub-delete" data-value="${esc(sub.id)}">${esc(t("common.delete"))}</button>
      </div>
    </div>`;
  }
  const body = `
    <div class="field-row"><div class="flabel">${esc(t("sub.new"))}</div><div class="fcontrol" style="display:flex;gap:6px;flex-wrap:wrap">
      <input type="text" data-field="url" value="${esc(f.url || "")}" placeholder="${esc(t("sub.urlPh2"))}" style="flex:1 1 220px">
      <input type="text" data-field="name" value="${esc(f.name || "")}" placeholder="${esc(t("sub.namePh2"))}" style="width:140px">
      <button class="btn primary" data-action="sub-add">${esc(t("sub.add"))}</button>
    </div></div>
    <div style="display:flex;gap:8px;align-items:center;margin:6px 0 10px">
      <button class="btn small" data-action="sub-refresh-all" ${state.subscriptionBusy ? "disabled" : ""}>${esc(t("sub.refreshAll"))}</button>
      <span class="hint">${esc(t("sub.autoHint"))}</span>
    </div>
    ${items || `<div class="hint">${esc(t("sub.none"))}</div>`}
  `;
  return modalShell(t("sub.title"), body, "", "wide");
}

/* --- маршруты --- */

function renderRoutesModal() {
  const plan = state.plan || { rows: [], conflicts: [], idle: [] };
  const rows = (plan.rows || []).map((r) => `<tr>
    <td class="mono">${esc(r.prefix)}</td>
    <td>${esc(r.profileName)}</td>
    <td>${esc(r.engine === "xray" ? "Xray" : r.engine === "amneziawg" ? "AmneziaWG" : "WireGuard")}</td>
    <td>${r.isDefault ? `<span class="badge primary">${esc(t("routes.default"))}</span>` : ""}</td>
  </tr>`).join("");
  const conflicts = (plan.conflicts || []).map((c) => `<li>${esc(t("routes.conflictLine", { prefix: c.prefix, winner: c.winnerName, loser: c.loserName }))}</li>`).join("");
  const body = `
    <div class="group-title">${esc(t("routes.plan"))}${plan.fullCover ? esc(t("routes.fullCover")) : ""}</div>
    ${plan.primaryName ? `<div class="hint" style="margin-bottom:6px">${esc(t("routes.primary"))} <b>${esc(plan.primaryName)}</b> · ${esc(t("routes.dns"))} <span class="mono">${esc((state.dns || []).join(", ") || "—")}</span></div>` : `<div class="hint" style="margin-bottom:6px">${esc(t("routes.noActive"))}</div>`}
    ${rows ? `<div class="route-table-wrap"><table class="route-table"><thead><tr><th>${esc(t("routes.thPrefix"))}</th><th>${esc(t("routes.thProfile"))}</th><th>${esc(t("routes.thEngine"))}</th><th>${esc(t("routes.thRole"))}</th></tr></thead><tbody>${rows}</tbody></table></div>` : `<div class="hint">${esc(t("routes.none"))}</div>`}
    ${conflicts ? `<div class="group-title" style="margin-top:12px">${esc(t("routes.conflicts"))}</div><ul class="warn-list">${conflicts}</ul>` : ""}
    ${(plan.idle || []).length ? `<div class="hint" style="margin-top:8px">${esc(t("routes.idle"))} ${esc(plan.idle.join(", "))}</div>` : ""}
  `;
  return modalShell(t("routes.title"), body, `<button class="btn small" data-action="routes-refresh">${esc(t("routes.refreshSnapshot"))}</button>`, "wide");
}

/* --- настройки --- */

function prefSelect(field, value, options) {
  const opts = options.map(([v, label]) => `<option value="${v}" ${value === v ? "selected" : ""}>${esc(label)}</option>`).join("");
  return `<select data-field="${field}">${opts}</select>`;
}

function renderSettingsModal() {
  const f = modal.form;
  const body = `<div class="settings-form">
    <div class="group-title">${esc(t("settings.interface"))}</div>
    <div class="field-row"><div class="flabel">${esc(t("settings.language"))}</div><div class="fcontrol">${prefSelect("language", prefs.language, [["ru", "Русский"], ["en", "English"]])}</div></div>
    <div class="field-row"><div class="flabel">${esc(t("settings.theme"))}</div><div class="fcontrol">${prefSelect("theme", prefs.theme, [["light", t("settings.themeLight")], ["dark", t("settings.themeDark")]])}</div></div>
    <div class="group-title" style="margin-top:12px">${esc(t("settings.network"))}</div>
    <div class="field-row"><div class="flabel">${esc(t("settings.rights"))}</div><div class="fcontrol">${state.admin ? `<span class="status-line ok">${esc(t("settings.admin"))}</span>` : `<span class="status-line warn">${esc(t("settings.notAdmin"))}</span>`}</div></div>
    ${state.platformNote ? `<div class="field-row"><div class="flabel"></div><div class="fcontrol hint">${esc(locBackend(state.platformNote))}</div></div>` : ""}
    <div class="field-row"><div class="flabel">Kill Switch</div><div class="fcontrol"><label class="check-label"><input type="checkbox" data-field="killSwitch" ${f.killSwitch ? "checked" : ""}> ${esc(t("settings.killSwitch"))}</label>
      <div class="hint check-hint">${esc(state.killSwitchActive ? t("settings.ksActive") : t("settings.ksInactive"))}${state.killSwitchError ? ` · ${esc(t("settings.ksError", { err: state.killSwitchError }))}` : ""}</div>
    </div></div>
    <div class="field-row"><div class="flabel">${esc(t("settings.autostart"))}</div><div class="fcontrol">
      <label class="check-label"><input type="checkbox" data-field="autoStart" ${f.autoStart ? "checked" : ""} ${state.supported ? "" : "disabled"}> ${esc(t("settings.autostartLabel"))}</label>
      <div class="hint check-hint">${esc(state.supported ? t("settings.autostartHint") : t("settings.autostartWinOnly"))}</div>
    </div></div>
    <div class="field-row"><div class="flabel">${esc(t("settings.manifest"))}</div><div class="fcontrol"><input type="text" data-field="manifestUrl" value="${esc(f.manifestUrl)}" placeholder="${esc(t("settings.manifestPh"))}" style="width:100%"></div></div>
    <div class="group-title" style="margin-top:12px">${esc(t("settings.tunnelActions"))}</div>
    <div class="field-row"><div class="flabel">${esc(t("settings.selectedTunnel"))}</div><div class="fcontrol settings-actions">
      <button class="btn small" data-action="import-file">${esc(t("tip.import"))}</button>
    </div></div>
    <div class="field-row"><div class="flabel"></div><div class="fcontrol"><button class="btn small danger" data-action="disconnect-all" ${state.connectedAny ? "" : "disabled"}>${esc(t("settings.disconnectAll"))}</button></div></div>
  </div>`;
  const foot = `<button class="btn" data-action="modal-close">${esc(t("common.close"))}</button><button class="btn primary" data-action="settings-save">${esc(t("common.save"))}</button>`;
  return modalShell(t("settings.title"), body, foot, "medium");
}

function cardPeer(p) {
  const d = p.details || {};
  if (p.engine === "xray") {
    const x = d.xray;
    if (!x) return "";
    return `<div class="group"><div class="group-title">${esc(t("card.connection"))}</div>
      <div class="form-row"><div class="label">${esc(t("field.server"))}</div><div class="value mono">${esc(x.server)}:${esc(x.port)}</div></div>
      <div class="form-row"><div class="label">${esc(t("field.protocol"))}</div><div class="value">${esc(x.protocol || "—")}</div></div>
      <div class="form-row"><div class="label">${esc(t("field.transport"))}</div><div class="value">${esc(x.transport || "tcp")}</div></div>
      <div class="form-row"><div class="label">${esc(t("field.security"))}</div><div class="value">${esc(x.security || "none")}</div></div>
      ${x.sni ? `<div class="form-row"><div class="label">${esc(t("field.sni"))}</div><div class="value mono">${esc(x.sni)}</div></div>` : ""}
    </div>`;
  }
  const peer = d.peer;
  if (!peer) return `<div class="group"><div class="group-title">${esc(t("card.peer"))}</div><div class="hint">${esc(t("peer.none"))}</div></div>`;
  const rows = [];
  if (peer.publicKey) rows.push(`<div class="form-row"><div class="label">${esc(t("field.publicKey"))}</div><div class="value mono">${esc(peer.publicKey)}</div></div>`);
  if (peer.endpoint) rows.push(`<div class="form-row"><div class="label">${esc(t("field.endpoint"))}</div><div class="value mono">${esc(peer.endpoint)}</div></div>`);
  if (peer.allowedIps && peer.allowedIps.length) rows.push(`<div class="form-row"><div class="label">${esc(t("field.allowedIps"))}</div><div class="value mono">${esc(peer.allowedIps.join(", "))}</div></div>`);
  rows.push(`<div class="form-row"><div class="label">${esc(t("field.presharedKey"))}</div><div class="value">${peer.preshared ? esc(t("peer.presharedSet")) : esc(t("peer.presharedNo"))}</div></div>`);
  rows.push(`<div class="form-row"><div class="label">${esc(t("field.keepalive"))}</div><div class="value">${peer.keepalive || esc(t("peer.keepaliveOff"))}</div></div>`);
  return `<div class="group"><div class="group-title">${esc(t("card.peer"))}</div>${rows.join("")}</div>`;
}

function renderDetailsModal() {
  const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
  if (!p) return "";
  const body = cardInterface(p, true) + cardPeer(p);
  return modalShell(p.name, body, `<button class="btn" data-action="modal-close">${esc(t("common.close"))}</button>`, "wide");
}

/* --- тест скорости --- */

function speedtestStageText(sv) {
  if (sv.error) return t("speedTest.error", { err: locBackend(sv.error) });
  switch (sv.stage) {
    case "ping": return t("speedTest.stage.ping");
    case "download": return t("speedTest.stage.download");
    case "upload": return t("speedTest.stage.upload");
    case "done": return t("speedTest.done");
    default: return "";
  }
}

function renderSpeedtestModal() {
  const sv = (state && state.speedTest) || {};
  const running = !!sv.running;
  const canAgain = sv.stage === "done" || sv.stage === "error";
  const pct = Math.max(0, Math.min(100, Math.round((sv.progress || 0) * 100)));
  const body = `<div class="speedtest">
    <div class="speedtest-grid">
      <div class="speedtest-tile"><div class="eyebrow">${esc(t("speedTest.ping"))}</div><div class="speedtest-val"><b id="st-ping">${sv.pingMs ? esc(sv.pingMs) : "—"}</b><span> ms</span></div></div>
      <div class="speedtest-tile"><div class="eyebrow">${esc(t("speedTest.download"))}</div><div class="speedtest-val"><b id="st-dl">${sv.downloadMbps ? esc(sv.downloadMbps.toFixed(1)) : "—"}</b><span> ${esc(t("speed.mbps"))}</span></div></div>
      <div class="speedtest-tile"><div class="eyebrow">${esc(t("speedTest.upload"))}</div><div class="speedtest-val"><b id="st-ul">${sv.uploadMbps ? esc(sv.uploadMbps.toFixed(1)) : "—"}</b><span> ${esc(t("speed.mbps"))}</span></div></div>
    </div>
    <div class="speedtest-progress ${running ? "running" : ""}" id="st-progress-wrap"><div class="speedtest-bar" id="st-bar" style="width:${pct}%"></div></div>
    <div class="speedtest-stage ${sv.error ? "err" : ""}" id="st-stage">${esc(speedtestStageText(sv) || t("speedTest.hint"))}</div>
    <div class="hint">${esc(t("speedTest.hint"))}</div>
  </div>`;
  const foot = `<button class="btn" data-action="modal-close">${esc(t("common.close"))}</button><button class="btn primary" id="st-run" data-action="speedtest-run" ${running ? "disabled" : ""}>${esc(t(running ? "speedTest.running" : canAgain ? "speedTest.again" : "speedTest.run"))}</button>`;
  return modalShell(t("speedTest.title"), body, foot, "medium");
}

function updateSpeedtestModal() {
  const sv = (state && state.speedTest) || {};
  const set = (id, v) => { const el = document.getElementById(id); if (el) el.textContent = v; };
  set("st-ping", sv.pingMs ? String(sv.pingMs) : "—");
  set("st-dl", sv.downloadMbps ? sv.downloadMbps.toFixed(1) : "—");
  set("st-ul", sv.uploadMbps ? sv.uploadMbps.toFixed(1) : "—");
  const bar = document.getElementById("st-bar");
  if (bar) bar.style.width = Math.max(0, Math.min(100, Math.round((sv.progress || 0) * 100))) + "%";
  const wrap = document.getElementById("st-progress-wrap");
  if (wrap) wrap.classList.toggle("running", !!sv.running);
  const stage = document.getElementById("st-stage");
  if (stage) {
    stage.textContent = speedtestStageText(sv) || t("speedTest.hint");
    stage.classList.toggle("err", !!sv.error);
  }
  const run = document.getElementById("st-run");
  if (run) {
    const canAgain = sv.stage === "done" || sv.stage === "error";
    run.disabled = !!sv.running;
    run.textContent = t(sv.running ? "speedTest.running" : canAgain ? "speedTest.again" : "speedTest.run");
  }
}

/* --- о программе --- */

function renderAppUpdateModal() {
  const st = state || {};
  const installing = !!st.appUpdateInstalling;
  const stage = st.appUpdateStage || "";
  const pct = Math.max(0, Math.min(100, Math.round((st.appUpdateProgress || 0) * 100)));
  let statusText = st.appUpdateStatus ? locBackend(st.appUpdateStatus) : "";
  if (installing) {
    statusText = stage === "install" ? t("appUpdate.installing") : t("appUpdate.downloading", { p: pct });
  } else if (stage === "done") {
    statusText = t("appUpdate.done");
  }
  const progress = `<div class="speedtest-progress ${installing ? "running" : ""}" id="au-progress" style="${installing ? "" : "display:none"}"><div class="speedtest-bar" id="au-bar" style="width:${stage === "install" ? 100 : pct}%"></div></div>`;
  const body = `<div class="app-update-box">
    <div class="app-update-title">${esc(t("appUpdate.availableText", { v: st.latestVersion || "…" }))}</div>
    <div class="hint">${esc(t("appUpdate.currentText", { v: st.appVersion || "" }))}</div>
    ${progress}
    <div class="app-update-status" id="au-status">${esc(statusText)}</div>
    <div class="hint">${esc(t("appUpdate.restartHint"))}</div>
  </div>`;
  const foot = `<button class="btn" data-action="modal-close" ${installing ? "disabled" : ""}>${esc(t("appUpdate.later"))}</button><button class="btn primary" id="au-install" data-action="app-update-install" ${installing ? "disabled" : ""}>${esc(t("appUpdate.install"))}</button>`;
  return modalShell(t("appUpdate.title"), body, foot, "narrow");
}

function updateAppUpdateModal() {
  const st = state || {};
  const installing = !!st.appUpdateInstalling;
  const stage = st.appUpdateStage || "";
  const pct = Math.max(0, Math.min(100, Math.round((st.appUpdateProgress || 0) * 100)));
  const status = document.getElementById("au-status");
  if (status) {
    let text = st.appUpdateStatus ? locBackend(st.appUpdateStatus) : "";
    if (installing) text = stage === "install" ? t("appUpdate.installing") : t("appUpdate.downloading", { p: pct });
    else if (stage === "done") text = t("appUpdate.done");
    status.textContent = text;
  }
  const bar = document.getElementById("au-bar");
  if (bar) bar.style.width = (stage === "install" ? 100 : pct) + "%";
  const prog = document.getElementById("au-progress");
  if (prog) {
    prog.style.display = installing ? "" : "none";
    prog.classList.toggle("running", installing);
  }
  const btn = document.getElementById("au-install");
  if (btn) btn.disabled = installing;
}

function renderAbout() {
  const el = $("#about-panel");
  if (!el || !state) return;
  const engines = state.engines || [];
  const status = state.appUpdateStatus ? locBackend(state.appUpdateStatus) : "";
  const lines = engines.map((e) => `<div class="about-engine">
      <span class="about-eng-dot ${e.ready ? "ok" : ""}"></span>
      <span class="about-eng-name">${esc(e.title)}</span>
      ${e.version ? `<span class="hint">${esc(e.version)}</span>` : ""}
      <span class="badge ${e.ready ? "primary" : ""}">${esc(e.ready ? t("engines.ready") : t("engines.notFound"))}</span>
      <div class="about-eng-extra">${e.path ? `<span class="hint mono">${esc(e.path)}</span>` : ""}${e.note ? `<span class="hint">${esc(locBackend(e.note))}</span>` : ""}</div>
    </div>`).join("");
  el.innerHTML = `<div class="card about-hero">
      <div class="about-badge"><img src="shield.png" alt="" /></div>
      <div class="about-main">
        <div class="about-name">Krilvox</div>
        <div class="about-ver">${esc(t("about.version", { v: state.appVersion || "" }))}</div>
        <div class="about-desc">${esc(t("about.desc"))}</div>
        <div class="about-actions">
          <button class="btn primary" data-action="app-update-check" ${state.appUpdateBusy ? "disabled" : ""}>${esc(t("appUpdate.check"))}</button>
          ${state.updateAvailable ? `<button class="btn" data-action="open-app-update">${esc(t("appUpdate.openModal"))}</button>` : ""}
          <button class="btn" data-action="open-repo">${esc(t("about.repo"))}</button>
        </div>
        ${status ? `<div class="about-status">${esc(status)}</div>` : ""}
      </div>
    </div>
    <div class="group"><div class="group-title">${esc(t("about.engines"))}</div><div class="about-engines">${lines || `<div class="hint">—</div>`}</div>
      <div class="sub-actions" style="margin-top:10px">
        <button class="btn small" data-action="engines-check" ${state.updateBusy ? "disabled" : ""}>${esc(t("engines.check"))}</button>
      </div>
      ${state.updateStatus ? `<div class="hint" style="margin-top:6px">${esc(locBackend(state.updateStatus))}</div>` : ""}
      <div class="hint" style="margin-top:4px">${esc(t("engines.manifestHint"))}</div>
    </div>
    <div class="about-foot">${esc(t("about.foot"))}</div>`;
}

function renderConfirmModal() {
  const body = `<div class="confirm-text">${esc(modal.text)}</div>`;
  const foot = `<button class="btn" data-action="modal-close">${esc(t("common.cancel"))}</button><button class="btn danger" data-action="confirm-ok">${esc(modal.okText || t("common.delete"))}</button>`;
  return modalShell(modal.title, body, foot, "narrow");
}

/* ---------- Состояние и события ---------- */

function applyState(st) {
  state = st;
  if (updateCheckPending && !st.appUpdateBusy && st.appUpdateStatus !== updateCheckPrevStatus) {
    updateCheckPending = false;
    if (st.updateAvailable) openModal({ type: "app-update" });
  }
  syncPrefsFromState(st);
  renderList();
  const sel = window.getSelection ? window.getSelection() : null;
  const details = $("#details-panel");
  const selInDetails = !!(sel && !sel.isCollapsed && details && sel.anchorNode && details.contains(sel.anchorNode));
  if (!selInDetails) renderDetails();
  renderLogs();
  renderAbout();
  if (modal) renderModal(false);
  if (st.toast && st.toast.id && st.toast.id !== lastToastId) {
    lastToastId = st.toast.id;
    showToast(st.toast);
  }
}

function scheduleToastHide(el) {
  clearTimeout(el._hideTimer);
  el._hideTimer = setTimeout(() => {
    el.style.opacity = "0";
    el.style.transition = "opacity .3s";
    el._removeTimer = setTimeout(() => el.remove(), 350);
  }, 4200);
}

function showToast(toast) {
  const root = $("#toast-root");
  const text = locBackend(toast.text);
  const existing = root.querySelector(".toast");
  if (existing && existing.textContent === text) {
    scheduleToastHide(existing);
    return;
  }
  // Показываем только одно уведомление: новое заменяет предыдущее.
  root.replaceChildren();
  const el = document.createElement("div");
  el.className = "toast " + (toast.kind || "info");
  el.textContent = text;
  root.appendChild(el);
  scheduleToastHide(el);
}

/* ---------- Действия ---------- */

let ctxId = null;

function hideContextMenu() {
  const m = $("#context-menu");
  m.classList.add("hidden");
  ctxId = null;
}

function showContextMenu(x, y, p) {
  const m = $("#context-menu");
  ctxId = p.id;
  const connected = p.status === "connected";
  m.innerHTML = `
    <button class="menu-item" data-action="${connected ? "ctx-disconnect" : "ctx-connect"}">${esc(connected ? t("common.disconnect") : t("common.connect"))}</button>
    <button class="menu-item" data-action="ctx-edit">${esc(t("common.edit"))}</button>
    <div class="menu-sep"></div>
    <button class="menu-item danger" data-action="ctx-delete">${esc(t("common.delete"))}</button>`;
  m.classList.remove("hidden");
  m.style.left = Math.max(8, Math.min(x, window.innerWidth - m.offsetWidth - 8)) + "px";
  m.style.top = Math.max(8, Math.min(y, window.innerHeight - m.offsetHeight - 8)) + "px";
}

function switchTab(value) {
  activeTab = value;
  document.querySelectorAll(".tab").forEach((tab) => tab.classList.toggle("active", tab.dataset.tab === value));
  $("#view-tunnels").classList.toggle("hidden", value !== "tunnels");
  $("#view-logs").classList.toggle("hidden", value !== "logs");
  $("#view-about").classList.toggle("hidden", value !== "about");
  if (value === "logs") {
    const el = $("#log-list");
    const auto = $("#logs-autoscroll");
    if (el && (!auto || auto.checked)) el.scrollTop = el.scrollHeight;
  } else if (value === "about") {
    renderAbout();
  } else {
    const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
    if (p) requestAnimationFrame(() => drawSpeedChart(p));
  }
}

async function doAction(action, value, el) {
  switch (action) {
    case "tab":
      switchTab(value);
      break;
    case "toggle-lang":
      setPrefs({ language: prefs.language === "ru" ? "en" : "ru" });
      break;
    case "toggle-theme":
      setPrefs({ theme: prefs.theme === "light" ? "dark" : "light" });
      break;
    case "emoji-picker":
      showEmojiPicker(el);
      break;
    case "toggle-add-menu": {
      const menu = $("#add-menu");
      const btn = el;
      const open = menu.classList.toggle("hidden") === false;
      btn.classList.toggle("open", open);
      if (open) {
        const r = btn.getBoundingClientRect();
        menu.style.left = Math.max(8, Math.min(r.left, window.innerWidth - menu.offsetWidth - 8)) + "px";
        menu.style.bottom = (window.innerHeight - r.top + 6) + "px";
      }
      break;
    }
    case "select":
      call("Select", value);
      if (activeTab !== "tunnels") switchTab("tunnels");
      break;
    case "connect":
      call("Connect", value);
      break;
    case "disconnect":
      call("Disconnect", value);
      break;
    case "disconnect-all":
      call("DisconnectAll");
      break;
    case "edit-selected": {
      const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
      if (!p) { showToast({ kind: "warning", text: t("toast.selectFirst") }); break; }
      openEditor("edit", p);
      break;
    }
    case "open-editor-new":
      openEditor("new", null);
      break;
    case "delete-selected": {
      const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
      if (!p) { showToast({ kind: "warning", text: t("toast.selectFirst") }); break; }
      openModal({ type: "confirm", title: t("confirm.deleteTunnel"), text: t("confirm.deleteTunnelText", { name: p.name }), onOk: () => { call("DeleteProfile", p.id); } });
      break;
    }
    case "confirm-ok": {
      const m = modal;
      closeModal();
      if (m && m.onOk) m.onOk();
      break;
    }
    case "modal-close":
      closeModal();
      break;
    case "editor-save":
      saveEditor();
      break;
    case "import-file":
      if (modal) closeModal();
      importFileDialog();
      break;
    case "open-add-subscription":
      openModal({ type: "subscription-add", form: { url: "", name: "" } });
      break;
    case "open-subscriptions":
      openModal({ type: "subscriptions", form: { url: "", name: "" } });
      break;
    case "open-routes":
      call("Refresh");
      openModal({ type: "routes" });
      break;
    case "open-settings":
      openModal({ type: "settings", form: { killSwitch: !!(state && state.killSwitchSetting), autoStart: !!(state && state.autoStartSetting), manifestUrl: (state && state.manifestUrl) || "" } });
      break;
    case "open-details":
      openModal({ type: "details" });
      break;
    case "clear-logs":
      call("ClearLogs");
      break;
    case "copy-logs": {
      const text = (state && state.logs || []).map((l) => `[${l.time}] ${String(l.level).toUpperCase()} ${l.text}`).join("\n");
      try { await navigator.clipboard.writeText(text); showToast({ kind: "success", text: t("toast.logsCopied") }); } catch (e) { showToast({ kind: "warning", text: t("toast.copyFailed") }); }
      break;
    }
    case "sub-add": {
      const f = modal && modal.form;
      if (!f || !f.url.trim()) { showToast({ kind: "warning", text: t("toast.subUrl") }); break; }
      call("AddSubscription", f.url.trim(), (f.name || "").trim());
      if (modal && modal.type === "subscription-add") closeModal();
      else if (modal && modal.type === "subscriptions") { modal.form.url = ""; modal.form.name = ""; renderModal(true); showToast({ kind: "info", text: t("toast.subAdding") }); }
      break;
    }
    case "sub-refresh":
      call("RefreshSubscription", value);
      break;
    case "sub-refresh-all":
      call("RefreshAllSubscriptions");
      break;
    case "sub-delete": {
      const sub = (state.subscriptions || []).find((s) => s.id === value);
      openModal({ type: "confirm", title: t("confirm.deleteSub"), text: t("confirm.deleteSubText", { name: sub ? sub.name : value }), onOk: () => { call("DeleteSubscription", value); setTimeout(() => openModal({ type: "subscriptions", form: { url: "", name: "" } }), 150); } });
      break;
    }
    case "sub-member-connect":
      call("Connect", value);
      break;
    case "sub-member-disconnect":
      call("Disconnect", value);
      break;
    case "sub-member-select":
      call("Select", value);
      if (activeTab !== "tunnels") switchTab("tunnels");
      break;
    case "routes-refresh":
      call("Refresh");
      break;
    case "filter":
    case "set-filter":
      listView.filter = ["all", "working", "connected", "offline", "favorites"].includes(value) ? value : "all";
      saveView();
      closeFilterMenu();
      renderList();
      break;
    case "toggle-filter-menu": {
      const menu = $("#filter-menu");
      const btn = el;
      const open = menu.classList.toggle("hidden") === false;
      btn.classList.toggle("open", open);
      if (open) {
        renderFilterMenu();
        const r = btn.getBoundingClientRect();
        menu.style.left = Math.max(8, Math.min(r.right - menu.offsetWidth, window.innerWidth - menu.offsetWidth - 8)) + "px";
        menu.style.top = Math.min(r.bottom + 6, window.innerHeight - menu.offsetHeight - 8) + "px";
      }
      break;
    }
    case "toggle-fav":
      toggleFav(value);
      break;
    case "ping": {
      if (!value) break;
      if (el) { el.classList.add("busy"); el.disabled = true; }
      try {
        const ms = await call("Ping", value);
        showToast({ kind: ms > 0 ? "success" : "warning", text: ms > 0 ? t("toast.pingResult", { ms }) : t("toast.pingFail") });
      } catch (e) {
        showToast({ kind: "warning", text: t("toast.pingFail") });
      } finally {
        const btn = document.querySelector('.ping-btn[data-value="' + CSS.escape(value) + '"]');
        if (btn) { btn.classList.remove("busy"); btn.disabled = false; }
      }
      break;
    }
    case "toggle-tor":
      call("SetTorEnabled", !state.torEnabled);
      break;
    case "refresh-tor":
      call("RefreshTor");
      break;
    case "copy-tor-addr": {
      const addr = state.torAddr || "127.0.0.1:19050";
      try { await navigator.clipboard.writeText(addr); showToast({ kind: "success", text: t("tor.copied", { addr }) }); } catch (e) { showToast({ kind: "warning", text: t("toast.copyFailed") }); }
      break;
    }
    case "open-speedtest":
      openModal({ type: "speedtest" });
      break;
    case "speedtest-run":
      call("RunSpeedTest");
      break;
    case "open-repo":
      call("OpenReleasePage", "https://github.com/krilvox/krilvox/");
      break;
    case "win-min":
      call("WindowMinimise");
      break;
    case "win-max":
      call("WindowToggleMaximise");
      break;
    case "win-close":
      call("WindowClose");
      break;
    case "engines-check":
      call("CheckUpdates");
      break;
    case "app-update-check":
      updateCheckPending = true;
      updateCheckPrevStatus = (state && state.appUpdateStatus) || "";
      call("CheckAppUpdate");
      break;
    case "open-app-update":
      openModal({ type: "app-update" });
      break;
    case "app-update-install":
      call("InstallAppUpdate");
      break;
    case "app-update-download": {
      const url = state && (state.releaseDownloadUrl || state.releaseUrl);
      if (url) call("OpenReleasePage", url);
      break;
    }
    case "engine-update":
      call("InstallUpdate", value);
      break;
    case "engine-install-file": {
      try {
        const path = await wails.Dialogs.OpenFile({ Title: t("engines.zipDialogTitle"), Filters: [{ DisplayName: t("engines.zipFilter"), Pattern: "*.zip" }] });
        if (path) call("InstallArchivePath", value, path);
      } catch (e) { showToast({ kind: "warning", text: t("toast.fileDialogUnavailable") }); }
      break;
    }
    case "ctx-connect":
      if (ctxId) call("Connect", ctxId);
      hideContextMenu();
      break;
    case "ctx-disconnect":
      if (ctxId) call("Disconnect", ctxId);
      hideContextMenu();
      break;
    case "ctx-edit": {
      const cp = state && (state.profiles || []).find((x) => x.id === ctxId);
      hideContextMenu();
      if (cp) openEditor("edit", cp);
      break;
    }
    case "ctx-delete": {
      const cp = state && (state.profiles || []).find((x) => x.id === ctxId);
      hideContextMenu();
      if (cp) openModal({ type: "confirm", title: t("confirm.deleteTunnel"), text: t("confirm.deleteTunnelText", { name: cp.name }), onOk: () => { call("DeleteProfile", cp.id); } });
      break;
    }
    case "settings-save": {
      if (!modal) break;
      const f = modal.form;
      call("SetSettings", !!f.killSwitch, (f.manifestUrl || "").trim());
      if (!!f.autoStart !== !!(state && state.autoStartSetting)) call("SetAutoStart", !!f.autoStart);
      const commit = { ...prefs };
      modal.origPrefs = null;
      pendingPrefs = true;
      call("SetUIPrefs", commit.language, commit.theme, commit.accent)
        .catch(() => { showToast({ kind: "warning", text: t("toast.prefsSaveFailed") }); })
        .finally(() => { pendingPrefs = false; });
      showToast({ kind: "success", text: t("toast.settingsSaved") });
      closeModal();
      break;
    }
  }
}

function openEditor(mode, p) {
  const form = p ? {
    name: p.name,
    engine: p.engine,
    priority: String(p.priority || 1),
    raw: p.raw || "",
    routeOverride: (p.routeOverride || []).join(", "),
    hostMasks: (p.hostMasks || []).join(", "),
    dnsOverride: (p.dnsOverride || []).join(", "),
    dnsDomains: (p.dnsDomains || []).join(", "),
  } : { name: "", engine: "auto", priority: "1", raw: "", routeOverride: "", hostMasks: "", dnsOverride: "", dnsDomains: "" };
  openModal({ type: "editor", mode, id: p ? p.id : "", form, preview: null, fresh: true });
  if (form.raw) requestPreview();
}

function saveEditor() {
  if (!modal || modal.type !== "editor") return;
  const f = modal.form;
  const splitList = (s) => String(s || "").split(/[\s,;]+/).map((x) => x.trim()).filter(Boolean);
  let engine = f.engine;
  if (engine === "auto") {
    const raw = f.raw || "";
    if (raw.trimStart().startsWith("{") || /^[a-z0-9]+:\/\//i.test(raw.trimStart())) engine = "xray";
    else if (/(^|\n)\s*(jc|jmin|jmax|s1|s2|h1)\s*=/i.test(raw)) engine = "amneziawg";
    else engine = "wireguard";
  }
  const req = {
    id: modal.mode === "edit" ? modal.id : "",
    name: (f.name || "").trim(),
    engine,
    raw: f.raw || "",
    priority: parseInt(f.priority, 10) || 1,
    routeOverride: splitList(f.routeOverride),
    hostMasks: splitList(f.hostMasks),
    dnsOverride: splitList(f.dnsOverride),
    dnsDomains: splitList(f.dnsDomains),
  };
  if (!req.name) { showToast({ kind: "warning", text: t("toast.nameRequired") }); return; }
  call("SaveProfile", req);
  closeModal();
}

async function importFileDialog() {
  try {
    const path = await wails.Dialogs.OpenFile({
      Title: t("dialog.importTitle"),
      Filters: [
        { DisplayName: t("dialog.filtersConfig"), Pattern: "*.conf;*.json;*.txt;*.wg;*.awg;*.yaml;*.yml" },
        { DisplayName: t("dialog.filtersAll"), Pattern: "*.*" },
      ],
    });
    if (path) call("ImportFile", path, "");
  } catch (e) {
    showToast({ kind: "warning", text: t("toast.fileDialogUnavailable") });
  }
}

/* ---------- Делегирование событий ---------- */

document.addEventListener("click", (ev) => {
  const emojiPop = $("#emoji-pop");
  if (emojiPop && !emojiPop.classList.contains("hidden")) {
    const pick = ev.target.closest("[data-emoji]");
    if (pick) {
      insertEmoji(pick.dataset.emoji);
      ev.preventDefault();
      return;
    }
    if (!ev.target.closest("#emoji-pop") && !ev.target.closest('[data-action="emoji-picker"]')) hideEmojiPop();
  }
  const cmenu = $("#context-menu");
  if (!cmenu.classList.contains("hidden") && !ev.target.closest("#context-menu")) hideContextMenu();
  const fmenu = $("#filter-menu");
  if (fmenu && !fmenu.classList.contains("hidden") && !ev.target.closest("#filter-menu") && !ev.target.closest('#filter-toggle')) closeFilterMenu();
  const menu = $("#add-menu");
  if (!menu.classList.contains("hidden") && ev.target.closest("#add-menu .menu-item")) closeAddMenu();
  else if (!menu.classList.contains("hidden") && !ev.target.closest("#add-menu") && !ev.target.closest('[data-action="toggle-add-menu"]')) closeAddMenu();
  const target = ev.target.closest("[data-action]");
  if (!target) return;
  const action = target.dataset.action;
  if (action === "sub-auto") return; // обрабатывается в change
  if (target.tagName === "INPUT" && target.type === "checkbox") return;
  if (action === "select") {
    if (!target.classList.contains("tunnel-row")) return;
  }
  doAction(action, target.dataset.value || "", target);
});

document.addEventListener("dblclick", (ev) => {
  if (ev.target.closest(".titlebar") && !ev.target.closest("button")) {
    call("WindowToggleMaximise");
    return;
  }
  const row = ev.target.closest(".tunnel-row");
  if (!row || !state) return;
  if (activeTab !== "tunnels") switchTab("tunnels");
  const p = (state.profiles || []).find((x) => x.id === row.dataset.value);
  if (!p) return;
  if (p.status === "connected") call("Disconnect", p.id);
  else if (p.status !== "connecting" && p.status !== "disconnecting") call("Connect", p.id);
});

document.addEventListener("contextmenu", (ev) => {
  const row = ev.target.closest(".tunnel-row");
  if (!row || !state) return;
  ev.preventDefault();
  const p = (state.profiles || []).find((x) => x.id === row.dataset.value);
  if (!p) return;
  if (activeTab !== "tunnels") switchTab("tunnels");
  call("Select", p.id);
  showContextMenu(ev.clientX, ev.clientY, p);
});

document.addEventListener("change", (ev) => {
  const target = ev.target;
  if (target && target.id === "tunnel-sort") {
    listView.sort = target.value;
    saveView();
    renderList();
    return;
  }
  if (target.dataset && target.dataset.action === "sub-auto") {
    call("SetSubscriptionAutoUpdate", target.dataset.value, target.checked);
    return;
  }
  if (target.dataset && target.dataset.field && modal && modal.type === "editor") {
    if (target.dataset.field === "engine") {
      modal.form.engine = target.value;
      requestPreview();
    }
    return;
  }
  if (target.dataset && target.dataset.field && modal && modal.type === "settings") {
    const field = target.dataset.field;
    if (field === "language" || field === "theme" || field === "accent") {
      setPrefs({ [field]: target.value }, false);
      return;
    }
  }
});

document.addEventListener("input", (ev) => {
  const target = ev.target;
  if (target && target.id === "tunnel-search") {
    listView.search = target.value;
    saveView();
    renderList();
    return;
  }
  if (!modal) return;
  if (target.dataset && target.dataset.field) {
    const field = target.dataset.field;
    if (modal.type === "editor") {
      if (field === "raw") {
        modal.form.raw = target.value;
        updateEditorHighlight();
      } else if (target.type === "checkbox") {
        modal.form[field] = target.checked;
      } else {
        modal.form[field] = target.value;
      }
      if (field === "raw" || field === "engine") requestPreview();
    } else if (modal.form) {
      modal.form[field] = target.type === "checkbox" ? target.checked : target.value;
    }
  }
});

document.addEventListener("scroll", (ev) => {
  const target = ev.target;
  if (target && target.id === "editor-ta") {
    const hl = $("#editor-hl");
    if (hl) {
      hl.parentElement.scrollTop = target.scrollTop;
      hl.parentElement.scrollLeft = target.scrollLeft;
    }
  }
}, true);

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") {
    const pop = $("#emoji-pop");
    if (pop && !pop.classList.contains("hidden")) { hideEmojiPop(); return; }
    if (modal) closeModal();
    else {
      const menu = $("#add-menu");
      menu.classList.add("hidden");
      hideContextMenu();
    }
  }
  if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "s" && modal && modal.type === "editor") {
    ev.preventDefault();
    saveEditor();
  }
});

/* ---------- Запрет масштабирования и перезагрузки ---------- */

window.addEventListener("keydown", (ev) => {
  const k = (ev.key || "").toLowerCase();
  if ((ev.ctrlKey || ev.metaKey) && ["+", "=", "-", "_", "0", "r"].includes(k)) {
    ev.preventDefault();
    ev.stopPropagation();
    return;
  }
  if (["F5", "F3", "F7", "F12"].includes(ev.key)) {
    ev.preventDefault();
    ev.stopPropagation();
  }
}, true);

// Наведение на график: подсказка со значениями в точке.
document.addEventListener("mousemove", (ev) => {
  if (ev.target && ev.target.id === "speed-canvas") onChartMove(ev);
});
document.addEventListener("mouseleave", (ev) => {
  if (ev.target && ev.target.id === "speed-canvas") {
    chartHover = -1;
    updateChartTooltip();
    repaintChartSeries();
  }
}, true);

// Волновой эффект нажатия на кнопки.
const RIPPLE_SEL = ".btn, .hero-btn, .icon-ghost, .tool-btn, .add-button, .tb-btn, .nav-item, .search-filter-btn, .modal-close";
document.addEventListener("pointerdown", (ev) => {
  const el = ev.target.closest && ev.target.closest(RIPPLE_SEL);
  if (!el || el.disabled) return;
  const r = el.getBoundingClientRect();
  const d = Math.max(r.width, r.height) * 1.5;
  const span = document.createElement("span");
  span.className = "ripple";
  span.style.width = span.style.height = d + "px";
  span.style.left = (ev.clientX - r.left - d / 2) + "px";
  span.style.top = (ev.clientY - r.top - d / 2) + "px";
  el.appendChild(span);
  setTimeout(() => span.remove(), 650);
});

window.addEventListener("wheel", (ev) => {
  if (ev.ctrlKey || ev.metaKey) { ev.preventDefault(); return; }
  // Убираем «резиновый» скролл и прокрутку страницы за пределы списка:
  // колесо/тачпад не должны уходить за границы ближайшего скролл-контейнера.
  let sc = ev.target;
  while (sc && sc !== document.body && sc !== document.documentElement) {
    if (sc.nodeType === 1) {
      const cs = getComputedStyle(sc);
      if (/(auto|scroll)/.test(cs.overflowY) && sc.scrollHeight > sc.clientHeight + 1) break;
    }
    sc = sc.parentElement;
  }
  if (!sc || sc === document.body || sc === document.documentElement) { ev.preventDefault(); return; }
  const atTop = sc.scrollTop <= 0;
  const atBottom = sc.scrollTop + sc.clientHeight >= sc.scrollHeight - 1;
  if ((ev.deltaY < 0 && atTop) || (ev.deltaY > 0 && atBottom)) ev.preventDefault();
}, { passive: false });

/* ---------- Отчёт об ошибках интерфейса в журнал ---------- */

const uiErrSeen = new Map();
let uiErrWindow = 0;
let uiErrCount = 0;

function reportUIError(kind, err, source) {
  try {
    if (!window.wails) return;
    const now = Date.now();
    if (now - uiErrWindow > 60000) { uiErrWindow = now; uiErrCount = 0; }
    if (uiErrCount >= 30) return;
    let message = "unknown";
    let stack = "";
    if (err && typeof err === "object") {
      message = String(err.message || (err.reason && err.reason.message) || err.reason || err);
      if (err.stack) stack = String(err.stack);
    } else if (err != null) {
      message = String(err);
    }
    const key = kind + "|" + message;
    if (now - (uiErrSeen.get(key) || 0) < 5000) return;
    uiErrSeen.set(key, now);
    uiErrCount++;
    const p = call("LogUIError", kind, message.slice(0, 2000), String(source || "").slice(0, 500), stack.slice(0, 8000));
    if (p && typeof p.catch === "function") p.catch(() => {});
  } catch (e) { /* журнал недоступен */ }
}

window.addEventListener("error", (ev) => {
  reportUIError("error", ev.error || { message: ev.message }, `${ev.filename || ""}:${ev.lineno || 0}:${ev.colno || 0}`);
});
window.addEventListener("unhandledrejection", (ev) => {
  reportUIError("unhandledrejection", ev.reason, location.href);
});

/* ---------- Старт ---------- */

function start() {
  if (!window.wails) {
    setTimeout(start, 50);
    return;
  }
  wails.Events.On("state", (ev) => applyState(ev.data));
  call("GetState").then((st) => { if (st) applyState(st); }).catch((e) => console.error("GetState failed", e));
  window.addEventListener("resize", () => {
    const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
    if (p) drawSpeedChart(p);
  });
  setInterval(() => {
    if (!state) return;
    if (uptimeBase) {
      const el = $("#conn-uptime");
      if (el) el.textContent = fmtUptime(uptimeBase.sec + Math.floor((Date.now() - uptimeBase.at) / 1000));
    }
    const p = (state.profiles || []).find((x) => x.id === state.selectedId);
    if (p && (p.status === "connected" || p.trafficUpdated)) drawSpeedChart(p);
  }, 1000);
}

applyPrefs();
applyStaticI18n();
start();
