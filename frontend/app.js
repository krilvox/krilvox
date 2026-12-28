import { I18N, LANGS, THEMES, ACCENTS, BACKEND_MAP } from "./i18n.js";

const wails = window.wails;
const call = (method, ...args) => wails.Call.ByName("main.KVService." + method, ...args);

const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

let state = null;
let activeTab = "tunnels";
let modal = null;
let lastToastId = 0;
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

function themeIcon(theme) {
  if (theme === "dark") {
    return `<svg viewBox="0 0 20 20" fill="none"><path d="M15.5 12.6A6.5 6.5 0 0 1 7.4 4.5a6.5 6.5 0 1 0 8.1 8.1Z" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round"/></svg>`;
  }
  return `<svg viewBox="0 0 20 20" fill="none"><circle cx="10" cy="10" r="3.6" stroke="currentColor" stroke-width="1.7"/><path d="M10 1.8v2.4M10 15.8v2.4M1.8 10h2.4M15.8 10h2.4M4.2 4.2l1.7 1.7M14.1 14.1l1.7 1.7M15.8 4.2l-1.7 1.7M5.9 14.1l-1.7 1.7" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>`;
}

function applyStaticI18n() {
  document.querySelectorAll("[data-i18n]").forEach((el) => { el.textContent = t(el.dataset.i18n); });
  document.querySelectorAll("[data-i18n-title]").forEach((el) => {
    const v = t(el.dataset.i18nTitle);
    el.title = v;
    el.setAttribute("aria-label", v);
  });
}

function applyPrefs() {
  uiLang = prefs.language;
  document.documentElement.dataset.theme = prefs.theme;
  document.documentElement.dataset.accent = prefs.accent;
  document.documentElement.lang = prefs.language;
  const langBtn = $("#btn-lang");
  if (langBtn) langBtn.textContent = prefs.language === "ru" ? "EN" : "RU";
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
    accent: ACCENTS.includes(next.accent) ? next.accent : prefs.accent,
  };
  applyPrefs();
  savePrefs();
  applyStaticI18n();
  renderList();
  renderDetails();
  renderLogs();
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
    accent: ACCENTS.includes(st.accent) ? st.accent : prefs.accent,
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

function renderList() {
  const el = $("#tunnel-list");
  if (!state) return;
  const delBtn = $("#btn-delete");
  if (delBtn) delBtn.disabled = !state.selectedId;
  const prevScroll = el.scrollTop;
  const profiles = state.profiles || [];
  if (!profiles.length) {
    el.innerHTML = `<div class="empty-hint">${esc(t("list.empty1"))}<br>${esc(t("list.empty2"))}</div>`;
    return;
  }
  el.innerHTML = profiles.map((p) => `
    <div class="tunnel-row ${p.id === state.selectedId ? "selected" : ""}" data-action="select" data-value="${esc(p.id)}" title="${esc(p.name)}">
      <span class="status-icon">${statusIcon(p.status)}</span>
      <span class="name">${esc(p.name)}</span>
      ${p.subscriptionId ? `<span class="sub-badge">${esc(t("list.subBadge"))}</span>` : ""}
    </div>
  `).join("");
  el.scrollTop = prevScroll;
}

/* ---------- Панель деталей ---------- */

function cardInterface(p) {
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
  const actions = `<div class="actions-row">${btn}<button class="btn" data-action="edit-selected">${esc(t("common.edit"))}</button></div>`;
  return `<div class="group"><div class="group-title">${esc(t("card.interface"))}</div>${rows.join("")}${actions}</div>`;
}

function cardSpeed(p) {
  return `<div class="group">
    <div class="group-title">${esc(t("card.speed"))}</div>
    <div class="speed-legend">
      <span class="legend-item"><span class="dot rx"></span><span>${esc(t("speed.rx"))}: <b>${formatBps(p.rxRateBps)}</b> <span class="hint">(${formatBytes(p.rxBytes)})</span></span></span>
      <span class="legend-item"><span class="dot tx"></span><span>${esc(t("speed.tx"))}: <b>${formatBps(p.txRateBps)}</b> <span class="hint">(${formatBytes(p.txBytes)})</span></span></span>
    </div>
    <canvas id="speed-canvas"></canvas>
  </div>`;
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

function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

function drawSpeedChart(p) {
  const canvas = $("#speed-canvas");
  if (!canvas || !canvas.clientWidth || !canvas.clientHeight) return;
  const dpr = window.devicePixelRatio || 1;
  const w = canvas.clientWidth || 400, h = canvas.clientHeight || 150;
  if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
    canvas.width = Math.round(w * dpr);
    canvas.height = Math.round(h * dpr);
  }
  const ctx = canvas.getContext("2d");
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, w, h);
  const hist = (p && p.trafficHistory) || [];
  const max = Math.max(10, ...hist.map((x) => Math.max(x[0], x[1])), (p && p.rxRateBps) || 0, (p && p.txRateBps) || 0);
  // сетка
  ctx.strokeStyle = cssVar("--chart-grid") || "#eceef2";
  ctx.lineWidth = 1;
  for (let i = 1; i <= 3; i++) {
    const y = Math.round((h * i) / 4) + 0.5;
    ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y); ctx.stroke();
  }
  if (!hist.length) {
    ctx.fillStyle = cssVar("--chart-faint") || "#9ca3af";
    ctx.font = "12px 'Segoe UI', 'Segoe UI Emoji', 'Apple Color Emoji', 'Noto Color Emoji', sans-serif";
    ctx.fillText(t("chart.empty"), 12, 22);
    return;
  }
  const padX = 6, padY = 8;
  const step = (w - padX * 2) / 47;
  const baseY = h - padY;
  const pointsFor = (idx) => hist.map((pt, i) => ({
    x: padX + i * step,
    y: baseY - (pt[idx] / max) * (h - padY * 2),
  }));
  const series = [
    { pts: pointsFor(0), color: cssVar("--accent") || "#dc2626", rgb: cssVar("--accent-rgb") || "220, 38, 38" },
    { pts: pointsFor(1), color: cssVar("--chart-tx") || "#6b7280", rgb: cssVar("--chart-tx-rgb") || "107, 114, 128" },
  ];
  // Заливка-градиент под линией (сначала обе, чтобы не перекрывать линии).
  for (const sr of series) {
    const grad = ctx.createLinearGradient(0, padY, 0, baseY);
    grad.addColorStop(0, `rgba(${sr.rgb}, 0.28)`);
    grad.addColorStop(0.7, `rgba(${sr.rgb}, 0.08)`);
    grad.addColorStop(1, `rgba(${sr.rgb}, 0)`);
    ctx.fillStyle = grad;
    ctx.beginPath();
    sr.pts.forEach((pt, i) => { if (i === 0) ctx.moveTo(pt.x, pt.y); else ctx.lineTo(pt.x, pt.y); });
    ctx.lineTo(sr.pts[sr.pts.length - 1].x, baseY);
    ctx.lineTo(sr.pts[0].x, baseY);
    ctx.closePath();
    ctx.fill();
  }
  // Тонкие линии поверх заливки.
  for (const sr of series) {
    ctx.strokeStyle = sr.color;
    ctx.lineWidth = 1.75;
    ctx.lineJoin = "round";
    ctx.lineCap = "round";
    ctx.beginPath();
    sr.pts.forEach((pt, i) => { if (i === 0) ctx.moveTo(pt.x, pt.y); else ctx.lineTo(pt.x, pt.y); });
    ctx.stroke();
  }
}

let lastDetailsId = null;

function renderDetails() {
  const panel = $("#details-panel");
  if (!state) return;
  const p = (state.profiles || []).find((x) => x.id === state.selectedId);
  if (!p) {
    lastDetailsId = null;
    panel.innerHTML = `<div class="empty-hint" style="padding-top:80px">${esc(t("details.empty"))}</div>`;
    return;
  }
  const prevScroll = p.id === lastDetailsId ? panel.scrollTop : 0;
  lastDetailsId = p.id;
  panel.innerHTML = cardInterface(p) + cardSpeed(p) + cardPeer(p);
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
  const ae = document.activeElement;
  if (!force && ae && root.contains(ae)) return;
  if (force) hideEmojiPop();
  let html = "";
  switch (modal.type) {
    case "editor": html = renderEditorModal(); break;
    case "subscription-add": html = renderSubAddModal(); break;
    case "subscriptions": html = renderSubscriptionsModal(); break;
    case "routes": html = renderRoutesModal(); break;
    case "engines": html = renderEnginesModal(); break;
    case "settings": html = renderSettingsModal(); break;
    case "confirm": html = renderConfirmModal(); break;
  }
  const oldBody = root.querySelector(".modal-body");
  const prevBodyScroll = oldBody ? oldBody.scrollTop : 0;
  root.innerHTML = html;
  root.classList.remove("hidden");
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
        <div class="member-info"><div class="member-name">${esc(p.name)}</div><div class="member-ep">${esc(p.summary || "")}</div></div>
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
  const wsl = state.wsl || {};
  const wslBox = `<div class="preview-box">
      <div>${esc(wsl.present ? t("wsl.present") : t("wsl.absent"))}${wsl.adapter ? ` · ${esc(t("wsl.adapter"))}: <span class="mono">${esc(wsl.adapter)}</span>` : ""}${wsl.hostIp ? ` · ${esc(t("wsl.hostIp"))}: <span class="mono">${esc(wsl.hostIp)}</span>` : ""}</div>
      ${(wsl.distros || []).length ? `<div class="hint">${esc(t("wsl.distros"))}: ${esc(wsl.distros.join(", "))}</div>` : ""}
      ${wsl.note ? `<div class="hint" style="margin-top:4px">${esc(locBackend(wsl.note))}</div>` : ""}
      <div style="margin-top:6px"><button class="btn small" data-action="wsl-check">${esc(t("routes.wslCheck"))}</button></div>
    </div>`;
  const body = `
    <div class="group-title">${esc(t("routes.plan"))}${plan.fullCover ? esc(t("routes.fullCover")) : ""}</div>
    ${plan.primaryName ? `<div class="hint" style="margin-bottom:6px">${esc(t("routes.primary"))} <b>${esc(plan.primaryName)}</b> · ${esc(t("routes.dns"))} <span class="mono">${esc((state.dns || []).join(", ") || "—")}</span></div>` : `<div class="hint" style="margin-bottom:6px">${esc(t("routes.noActive"))}</div>`}
    ${rows ? `<div class="route-table-wrap"><table class="route-table"><thead><tr><th>${esc(t("routes.thPrefix"))}</th><th>${esc(t("routes.thProfile"))}</th><th>${esc(t("routes.thEngine"))}</th><th>${esc(t("routes.thRole"))}</th></tr></thead><tbody>${rows}</tbody></table></div>` : `<div class="hint">${esc(t("routes.none"))}</div>`}
    ${conflicts ? `<div class="group-title" style="margin-top:12px">${esc(t("routes.conflicts"))}</div><ul class="warn-list">${conflicts}</ul>` : ""}
    ${(plan.idle || []).length ? `<div class="hint" style="margin-top:8px">${esc(t("routes.idle"))} ${esc(plan.idle.join(", "))}</div>` : ""}
    <div class="group-title" style="margin-top:14px">WSL2</div>
    ${wslBox}
  `;
  return modalShell(t("routes.title"), body, `<button class="btn small" data-action="routes-refresh">${esc(t("routes.refreshSnapshot"))}</button>`, "wide");
}

/* --- движки --- */

function renderEnginesModal() {
  const engines = state.engines || [];
  const items = engines.map((e) => `
    <div class="engine-item">
      <div class="engine-head">
        <span class="engine-name">${esc(e.title)}</span>
        ${e.version ? `<span class="hint">${esc(e.version)}</span>` : ""}
        <span class="badge ${e.ready ? "primary" : ""}">${esc(e.ready ? t("engines.ready") : t("engines.notFound"))}</span>
      </div>
      ${e.path ? `<div class="engine-path mono">${esc(e.path)}</div>` : ""}
      <div class="engine-note">${esc(locBackend(e.note || ""))}</div>
      <div class="sub-actions">
        ${e.component === "xray" ? `<button class="btn small" data-action="engine-update" data-value="xray">${esc(t("engines.updateManifest"))}</button>` : ""}
        ${e.component === "xray" ? `<button class="btn small" data-action="engine-install-file" data-value="xray">${esc(t("engines.installZip"))}</button>` : ""}
      </div>
    </div>`).join("");
  const body = `
    <div style="display:flex;gap:8px;align-items:center;margin-bottom:10px;flex-wrap:wrap">
      <button class="btn small" data-action="engines-check" ${state.updateBusy ? "disabled" : ""}>${esc(t("engines.check"))}</button>
      <span class="hint">${esc(state.updateStatus ? locBackend(state.updateStatus) : t("engines.manifestHint"))}</span>
    </div>
    ${items}
  `;
  return modalShell(t("engines.title"), body, "", "wide");
}

/* --- настройки --- */

function prefSelect(field, value, options) {
  const opts = options.map(([v, label]) => `<option value="${v}" ${value === v ? "selected" : ""}>${esc(label)}</option>`).join("");
  return `<select data-field="${field}">${opts}</select>`;
}

function renderSettingsModal() {
  const f = modal.form;
  const wsl = state.wsl || {};
  const body = `
    <div class="group-title">${esc(t("settings.interface"))}</div>
    <div class="field-row"><div class="flabel">${esc(t("settings.language"))}</div><div class="fcontrol">${prefSelect("language", prefs.language, [["ru", "Русский"], ["en", "English"]])}</div></div>
    <div class="field-row"><div class="flabel">${esc(t("settings.theme"))}</div><div class="fcontrol">${prefSelect("theme", prefs.theme, [["light", t("settings.themeLight")], ["dark", t("settings.themeDark")]])}</div></div>
    <div class="field-row"><div class="flabel">${esc(t("settings.accent"))}</div><div class="fcontrol">${prefSelect("accent", prefs.accent, [
      ["red", t("settings.accentRed")], ["blue", t("settings.accentBlue")], ["green", t("settings.accentGreen")],
      ["purple", t("settings.accentPurple")], ["orange", t("settings.accentOrange")],
    ])}</div></div>
    <div class="group-title" style="margin-top:12px">${esc(t("settings.network"))}</div>
    <div class="field-row"><div class="flabel">${esc(t("settings.rights"))}</div><div class="fcontrol">${state.admin ? `<span class="status-line ok">${esc(t("settings.admin"))}</span>` : `<span class="status-line warn">${esc(t("settings.notAdmin"))}</span>`}</div></div>
    ${state.platformNote ? `<div class="field-row"><div class="flabel"></div><div class="fcontrol hint">${esc(locBackend(state.platformNote))}</div></div>` : ""}
    <div class="field-row"><div class="flabel">Kill Switch</div><div class="fcontrol"><label class="check-label"><input type="checkbox" data-field="killSwitch" ${f.killSwitch ? "checked" : ""}> ${esc(t("settings.killSwitch"))}</label>
      <div class="hint check-hint">${esc(state.killSwitchActive ? t("settings.ksActive") : t("settings.ksInactive"))}${state.killSwitchError ? ` · ${esc(t("settings.ksError", { err: state.killSwitchError }))}` : ""}</div>
    </div></div>
    <div class="field-row"><div class="flabel">${esc(t("settings.manifest"))}</div><div class="fcontrol"><input type="text" data-field="manifestUrl" value="${esc(f.manifestUrl)}" placeholder="${esc(t("settings.manifestPh"))}" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">WSL2</div><div class="fcontrol">
      <div class="preview-box">
        <div>${esc(wsl.present ? t("wsl.present") : t("wsl.absent"))}${wsl.adapter ? ` · ${esc(t("wsl.adapter"))}: <span class="mono">${esc(wsl.adapter)}</span>` : ""}${wsl.hostIp ? ` · ${esc(t("wsl.hostIp"))}: <span class="mono">${esc(wsl.hostIp)}</span>` : ""}</div>
        ${(wsl.distros || []).length ? `<div class="hint">${esc(t("wsl.distros"))}: ${esc(wsl.distros.join(", "))}</div>` : ""}
        ${wsl.note ? `<div class="hint" style="margin-top:4px">${esc(locBackend(wsl.note))}</div>` : ""}
      </div>
    </div></div>
    <div class="field-row"><div class="flabel"></div><div class="fcontrol"><button class="btn small danger" data-action="disconnect-all" ${state.connectedAny ? "" : "disabled"}>${esc(t("settings.disconnectAll"))}</button></div></div>
  `;
  const foot = `<button class="btn" data-action="modal-close">${esc(t("common.close"))}</button><button class="btn primary" data-action="settings-save">${esc(t("common.save"))}</button>`;
  return modalShell(t("settings.title"), body, foot, "medium");
}

function renderConfirmModal() {
  const body = `<div class="confirm-text">${esc(modal.text)}</div>`;
  const foot = `<button class="btn" data-action="modal-close">${esc(t("common.cancel"))}</button><button class="btn danger" data-action="confirm-ok">${esc(modal.okText || t("common.delete"))}</button>`;
  return modalShell(modal.title, body, foot, "narrow");
}

/* ---------- Состояние и события ---------- */

function applyState(st) {
  state = st;
  syncPrefsFromState(st);
  renderList();
  const sel = window.getSelection ? window.getSelection() : null;
  const details = $("#details-panel");
  const selInDetails = !!(sel && !sel.isCollapsed && details && sel.anchorNode && details.contains(sel.anchorNode));
  if (!selInDetails) renderDetails();
  renderLogs();
  if (modal) renderModal(false);
  if (st.toast && st.toast.id && st.toast.id !== lastToastId) {
    lastToastId = st.toast.id;
    showToast(st.toast);
  }
}

function showToast(toast) {
  const root = $("#toast-root");
  const el = document.createElement("div");
  el.className = "toast " + (toast.kind || "info");
  el.textContent = locBackend(toast.text);
  root.appendChild(el);
  while (root.children.length > 4) root.removeChild(root.firstChild);
  setTimeout(() => { el.style.opacity = "0"; el.style.transition = "opacity .3s"; setTimeout(() => el.remove(), 350); }, 4200);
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

async function doAction(action, value, el) {
  switch (action) {
    case "tab":
      activeTab = value;
      document.querySelectorAll(".tab").forEach((tab) => tab.classList.toggle("active", tab.dataset.tab === value));
      $("#view-tunnels").classList.toggle("hidden", value !== "tunnels");
      $("#view-logs").classList.toggle("hidden", value !== "logs");
      if (value === "logs") {
        const el = $("#log-list");
        const auto = $("#logs-autoscroll");
        if (el && (!auto || auto.checked)) el.scrollTop = el.scrollHeight;
      } else {
        const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
        if (p) requestAnimationFrame(() => drawSpeedChart(p));
      }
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
    case "open-engines":
      openModal({ type: "engines" });
      break;
    case "open-settings":
      openModal({ type: "settings", form: { killSwitch: !!(state && state.killSwitchSetting), manifestUrl: (state && state.manifestUrl) || "" } });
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
      break;
    case "routes-refresh":
      call("Refresh");
      break;
    case "wsl-check":
      call("CheckWSL");
      break;
    case "engines-check":
      call("CheckUpdates");
      break;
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
  const row = ev.target.closest(".tunnel-row");
  if (!row || !state) return;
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
  call("Select", p.id);
  showContextMenu(ev.clientX, ev.clientY, p);
});

document.addEventListener("change", (ev) => {
  const target = ev.target;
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

window.addEventListener("wheel", (ev) => {
  if (ev.ctrlKey || ev.metaKey) ev.preventDefault();
}, { passive: false });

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
    const p = (state.profiles || []).find((x) => x.id === state.selectedId);
    if (p && (p.status === "connected" || p.trafficUpdated)) drawSpeedChart(p);
  }, 1000);
}

applyPrefs();
applyStaticI18n();
start();
