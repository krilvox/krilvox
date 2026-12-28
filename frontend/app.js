const wails = window.wails;
const call = (method, ...args) => wails.Call.ByName("main.KVService." + method, ...args);

const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

let state = null;
let activeTab = "tunnels";
let modal = null;
let lastToastId = 0;
let previewTimer = null;
const $ = (sel) => document.querySelector(sel);

/* ---------- Форматирование ---------- */

function formatBytes(n) {
  n = Number(n) || 0;
  const units = ["Б", "КиБ", "МиБ", "ГиБ", "ТиБ"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n.toFixed(0) : n.toFixed(n >= 100 ? 0 : n >= 10 ? 1 : 2)) + " " + units[i];
}

function formatBps(bps) {
  bps = Number(bps) || 0;
  const units = ["бит/с", "Кбит/с", "Мбит/с", "Гбит/с"];
  let i = 0;
  while (bps >= 1000 && i < units.length - 1) { bps /= 1000; i++; }
  return (i === 0 ? bps.toFixed(0) : bps.toFixed(bps >= 100 ? 0 : bps >= 10 ? 1 : 2)) + " " + units[i];
}

function formatTime(unix) {
  if (!unix) return "никогда";
  const d = new Date(unix * 1000);
  const p = (x) => String(x).padStart(2, "0");
  return `${p(d.getDate())}.${p(d.getMonth() + 1)}.${d.getFullYear()} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function statusIcon(status) {
  switch (status) {
    case "connected":
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="9" fill="#16a34a"/><path d="M5.5 10.5l3 3 6-7" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    case "connecting":
    case "disconnecting":
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="9" fill="#f59e0b"/><path d="M10 5v5l3 3" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>`;
    case "error":
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="9" fill="#dc2626"/><path d="M10 5.5v6M10 14.5v.01" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>`;
    default:
      return `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="8" fill="none" stroke="#9ca3af" stroke-width="2"/></svg>`;
  }
}

function statusLabel(status) {
  switch (status) {
    case "connected": return "Подключён";
    case "connecting": return "Подключение…";
    case "disconnecting": return "Отключение…";
    case "error": return "Ошибка";
    default: return "Отключён";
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
    const t = line.trimStart();
    const indent = line.slice(0, line.length - t.length);
    if (t.startsWith("#") || t.startsWith(";")) return indent + `<span class="hl-com">${esc(t)}</span>`;
    if (t.startsWith("[") && t.endsWith("]")) return indent + `<span class="hl-sec">${esc(t)}</span>`;
    const eq = t.indexOf("=");
    if (eq > 0) {
      const key = t.slice(0, eq).trim();
      const rest = t.slice(eq + 1);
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
  const prevScroll = el.scrollTop;
  const profiles = state.profiles || [];
  if (!profiles.length) {
    el.innerHTML = `<div class="empty-hint">Нет туннелей.<br>Нажмите «Добавить туннель».</div>`;
    return;
  }
  el.innerHTML = profiles.map((p) => `
    <div class="tunnel-row ${p.id === state.selectedId ? "selected" : ""}" data-action="select" data-value="${esc(p.id)}" title="${esc(p.name)}">
      <span class="status-icon">${statusIcon(p.status)}</span>
      <span class="name">${esc(p.name)}</span>
      ${p.subscriptionId ? `<span class="sub-badge">подписка</span>` : ""}
    </div>
  `).join("");
  el.scrollTop = prevScroll;
}

/* ---------- Панель деталей ---------- */

function cardInterface(p) {
  const statusCls = p.status === "connected" ? "ok" : p.status === "error" ? "err" : p.status === "connecting" || p.status === "disconnecting" ? "warn" : "muted";
  const d = p.details || {};
  const rows = [];
  rows.push(`<div class="form-row"><div class="label">Статус</div><div class="value"><span class="status-line ${statusCls}"><span class="status-icon">${statusIcon(p.status)}</span>${esc(statusLabel(p.status))}</span></div></div>`);
  if (p.error) rows.push(`<div class="form-row"><div class="label">Ошибка</div><div class="value error">${esc(p.error)}</div></div>`);
  const hint = (p.awgVersionHint || "").replace(/^AmneziaWG\s*/i, "");
  rows.push(`<div class="form-row"><div class="label">Движок</div><div class="value">${esc(p.engineLabel)}${hint ? ` <span class="hint">(${esc(hint)})</span>` : ""}</div></div>`);
  rows.push(`<div class="form-row"><div class="label">Интерфейс</div><div class="value mono">${esc(p.tunnelName)}</div></div>`);
  if (p.engine === "xray") {
    const x = d.xray;
    if (x) {
      rows.push(`<div class="form-row"><div class="label">Протокол</div><div class="value">${esc(x.protocol || "—")}${x.flow ? ` <span class="hint">flow: ${esc(x.flow)}</span>` : ""}</div></div>`);
      rows.push(`<div class="form-row"><div class="label">Сервер</div><div class="value mono">${esc(x.server)}:${esc(x.port)}</div></div>`);
      rows.push(`<div class="form-row"><div class="label">Транспорт</div><div class="value">${esc(x.transport || "tcp")}</div></div>`);
      rows.push(`<div class="form-row"><div class="label">Безопасность</div><div class="value">${esc(x.security || "none")}${x.sni ? ` <span class="hint">SNI: ${esc(x.sni)}</span>` : ""}</div></div>`);
    }
    if (p.socksPort) rows.push(`<div class="form-row"><div class="label">SOCKS5</div><div class="value mono">127.0.0.1:${p.socksPort}</div></div>`);
  } else {
    if (d.publicKey) rows.push(`<div class="form-row"><div class="label">Публичный ключ</div><div class="value mono">${esc(d.publicKey)}</div></div>`);
    rows.push(`<div class="form-row"><div class="label">Адреса</div><div class="value mono">${esc((d.addresses || []).join(", ") || "—")}</div></div>`);
    if (d.listenPort) rows.push(`<div class="form-row"><div class="label">Порт</div><div class="value">${esc(d.listenPort)}</div></div>`);
  }
  if (p.engine !== "xray" && p.endpoints && p.endpoints.length) {
    rows.push(`<div class="form-row"><div class="label">Сервер</div><div class="value mono">${esc(p.endpoints.join(", "))}</div></div>`);
  }
  if (p.effectiveRoutes && p.effectiveRoutes.length) {
    rows.push(`<div class="form-row"><div class="label">Маршруты</div><div class="value mono">${esc(p.effectiveRoutes.join(", "))}</div></div>`);
  }
  if (p.conflictNotes && p.conflictNotes.length) {
    rows.push(`<div class="form-row"><div class="label">Конфликты</div><div class="value"><ul class="warn-list">${p.conflictNotes.map((c) => `<li>${esc(c)}</li>`).join("")}</ul></div></div>`);
  }
  if (p.warnings && p.warnings.length) {
    rows.push(`<div class="form-row"><div class="label">Предупреждения</div><div class="value"><ul class="warn-list">${p.warnings.map((c) => `<li>${esc(c)}</li>`).join("")}</ul></div></div>`);
  }
  rows.push(`<div class="form-row"><div class="label">Приоритет</div><div class="value">${esc(p.priority)}</div></div>`);
  let btn;
  if (p.status === "connected") {
    btn = `<button class="btn danger" data-action="disconnect" data-value="${esc(p.id)}">Отключить</button>`;
  } else if (p.status === "connecting" || p.status === "disconnecting") {
    btn = `<button class="btn" disabled>${p.status === "connecting" ? "Подключение…" : "Отключение…"}</button>`;
  } else {
    btn = `<button class="btn primary" data-action="connect" data-value="${esc(p.id)}">Подключить</button>`;
  }
  const actions = `<div class="actions-row">${btn}<button class="btn small" data-action="edit-selected">Редактировать</button></div>`;
  return `<div class="group"><div class="group-title">Интерфейс</div>${rows.join("")}${actions}</div>`;
}

function cardSpeed(p) {
  return `<div class="group">
    <div class="group-title">Скорость</div>
    <div class="speed-legend">
      <span class="legend-item"><span class="dot rx"></span><span>Приём: <b>${formatBps(p.rxRateBps)}</b> <span class="hint">(${formatBytes(p.rxBytes)})</span></span></span>
      <span class="legend-item"><span class="dot tx"></span><span>Отдача: <b>${formatBps(p.txRateBps)}</b> <span class="hint">(${formatBytes(p.txBytes)})</span></span></span>
    </div>
    <canvas id="speed-canvas"></canvas>
  </div>`;
}

function cardPeer(p) {
  const d = p.details || {};
  if (p.engine === "xray") {
    const x = d.xray;
    if (!x) return "";
    return `<div class="group"><div class="group-title">Подключение</div>
      <div class="form-row"><div class="label">Сервер</div><div class="value mono">${esc(x.server)}:${esc(x.port)}</div></div>
      <div class="form-row"><div class="label">Протокол</div><div class="value">${esc(x.protocol || "—")}</div></div>
      <div class="form-row"><div class="label">Транспорт</div><div class="value">${esc(x.transport || "tcp")}</div></div>
      <div class="form-row"><div class="label">Безопасность</div><div class="value">${esc(x.security || "none")}</div></div>
      ${x.sni ? `<div class="form-row"><div class="label">SNI</div><div class="value mono">${esc(x.sni)}</div></div>` : ""}
    </div>`;
  }
  const peer = d.peer;
  if (!peer) return `<div class="group"><div class="group-title">Пир</div><div class="hint">В конфиге нет пиров.</div></div>`;
  const rows = [];
  if (peer.publicKey) rows.push(`<div class="form-row"><div class="label">Публичный ключ</div><div class="value mono">${esc(peer.publicKey)}</div></div>`);
  if (peer.endpoint) rows.push(`<div class="form-row"><div class="label">Endpoint</div><div class="value mono">${esc(peer.endpoint)}</div></div>`);
  if (peer.allowedIps && peer.allowedIps.length) rows.push(`<div class="form-row"><div class="label">AllowedIPs</div><div class="value mono">${esc(peer.allowedIps.join(", "))}</div></div>`);
  rows.push(`<div class="form-row"><div class="label">PresharedKey</div><div class="value">${peer.preshared ? "задан" : "нет"}</div></div>`);
  rows.push(`<div class="form-row"><div class="label">PersistentKeepalive</div><div class="value">${peer.keepalive || "выкл"}</div></div>`);
  return `<div class="group"><div class="group-title">Пир</div>${rows.join("")}</div>`;
}

function drawSpeedChart(p) {
  const canvas = $("#speed-canvas");
  if (!canvas) return;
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
  ctx.strokeStyle = "#eceef2";
  ctx.lineWidth = 1;
  for (let i = 1; i <= 3; i++) {
    const y = Math.round((h * i) / 4) + 0.5;
    ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y); ctx.stroke();
  }
  if (!hist.length) {
    ctx.fillStyle = "#9ca3af";
    ctx.font = "12px Segoe UI, sans-serif";
    ctx.fillText("Нет данных о скорости", 12, 22);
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
    { pts: pointsFor(0), color: "#dc2626", rgb: "220, 38, 38" },
    { pts: pointsFor(1), color: "#6b7280", rgb: "107, 114, 128" },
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

function renderDetails() {
  const panel = $("#details-panel");
  if (!state) return;
  const prevScroll = panel.scrollTop;
  const p = (state.profiles || []).find((x) => x.id === state.selectedId);
  if (!p) {
    panel.innerHTML = `<div class="empty-hint" style="padding-top:80px">Выберите туннель слева или добавьте новый.</div>`;
    return;
  }
  panel.innerHTML = cardInterface(p) + cardSpeed(p) + cardPeer(p);
  panel.scrollTop = prevScroll;
  requestAnimationFrame(() => drawSpeedChart(p));
}

/* ---------- Журнал ---------- */

function renderLogs() {
  if (!state) return;
  const el = $("#log-list");
  const auto = $("#logs-autoscroll");
  const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
  const logs = state.logs || [];
  el.innerHTML = logs.map((l) => `<div class="log-line ${esc(l.level)}"><span class="t">[${esc(l.time)}]</span> <span class="lv">${esc(String(l.level).toUpperCase())}</span> <span class="msg">${esc(l.text)}</span></div>`).join("");
  if ((!auto || auto.checked) || nearBottom) el.scrollTop = el.scrollHeight;
}

/* ---------- Модальные окна ---------- */

function openModal(m) {
  modal = m;
  $("#add-menu").classList.add("hidden");
  renderModal(true);
}

function closeModal() {
  modal = null;
  const root = $("#modal-root");
  root.classList.add("hidden");
  root.innerHTML = "";
}

function modalShell(title, body, foot, cls) {
  return `<div class="modal ${cls || ""}">
    <div class="modal-head"><div class="modal-title">${esc(title)}</div><button class="modal-close" data-action="modal-close" title="Закрыть"><svg viewBox="0 0 16 16" width="14" height="14"><path d="M3 3 L13 13 M13 3 L3 13" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg></button></div>
    <div class="modal-body">${body}</div>
    ${foot ? `<div class="modal-foot">${foot}</div>` : ""}
  </div>`;
}

function renderModal(force) {
  const root = $("#modal-root");
  if (!modal) { closeModal(); return; }
  const ae = document.activeElement;
  if (!force && modal.type !== "editor" && ae && root.contains(ae) && ["INPUT", "TEXTAREA", "SELECT"].includes(ae.tagName)) return;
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
  root.innerHTML = html;
  root.classList.remove("hidden");
  if (modal.type === "editor") {
    requestAnimationFrame(() => {
      updateEditorHighlight();
      const ta = $("#editor-ta");
      if (ta && force) { ta.focus(); ta.selectionStart = ta.selectionEnd = 0; }
    });
  }
}

/* --- редактор --- */

function renderEditorModal() {
  const m = modal;
  const f = m.form;
  const engineOpts = [
    ["auto", "Авто (по содержимому)"],
    ["wireguard", "WireGuard"],
    ["amneziawg", "AmneziaWG 3.1"],
    ["xray", "Xray (JSON / share-ссылка)"],
  ].map(([v, t]) => `<option value="${v}" ${f.engine === v ? "selected" : ""}>${esc(t)}</option>`).join("");
  const pv = m.preview;
  let previewHtml = `<span class="hint">Введите конфигурацию для проверки.</span>`;
  if (pv) {
    if (pv.ok) {
      previewHtml = `<div class="ok">✓ Конфигурация корректна${pv.engine ? ` (${esc(pv.engine)})` : ""}</div><div class="mono">${esc(pv.summary || "")}</div>${(pv.warnings || []).length ? `<ul class="warn-list">${pv.warnings.map((w) => `<li>${esc(w)}</li>`).join("")}</ul>` : ""}`;
    } else {
      previewHtml = `<div class="bad">✗ ${esc(pv.error || "Ошибка разбора")}</div>`;
    }
  }
  const body = `
    <div class="editor-meta">
      <div class="meta-field"><label>Имя</label><input type="text" data-field="name" value="${esc(f.name)}" placeholder="Название туннеля"></div>
      <div class="meta-field"><label>Движок</label><select data-field="engine">${engineOpts}</select></div>
      <div class="meta-field"><label>Приоритет</label><input type="text" data-field="priority" value="${esc(f.priority)}" inputmode="numeric" title="1–250, меньше — выше"></div>
    </div>
    <div class="field-row"><div class="flabel">Конфигурация</div><div class="fcontrol">
      <div class="editor-wrap">
        <pre class="editor-hl" aria-hidden="true"><code id="editor-hl"></code></pre>
        <textarea id="editor-ta" class="editor-input" spellcheck="false" data-field="raw" placeholder="[Interface]&#10;PrivateKey = ...&#10;...">${esc(f.raw)}</textarea>
      </div>
    </div></div>
    <div class="field-row"><div class="flabel">Маршруты</div><div class="fcontrol"><input type="text" data-field="routeOverride" value="${esc(f.routeOverride)}" placeholder="0.0.0.0/0, ::/0 — через запятую (пусто = из AllowedIPs)" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">DNS</div><div class="fcontrol"><input type="text" data-field="dnsOverride" value="${esc(f.dnsOverride)}" placeholder="1.1.1.1, 2606:4700:4700::1111 — через запятую" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">Домены DNS</div><div class="fcontrol"><input type="text" data-field="dnsDomains" value="${esc(f.dnsDomains)}" placeholder="example.com — через запятую (необязательно)" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">Проверка</div><div class="fcontrol"><div class="preview-box" id="editor-preview">${previewHtml}</div></div></div>
  `;
  const foot = `<button class="btn" data-action="modal-close">Отмена</button><button class="btn primary" data-action="editor-save">Сохранить</button>`;
  return modalShell(modal.mode === "edit" ? "Редактировать туннель" : "Новый туннель", body, foot, "wide");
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
            el.innerHTML = `<div class="ok">✓ Конфигурация корректна${data.engine ? ` (${esc(data.engine)})` : ""}</div><div class="mono">${esc(data.summary || "")}</div>${(data.warnings || []).length ? `<ul class="warn-list">${data.warnings.map((w) => `<li>${esc(w)}</li>`).join("")}</ul>` : ""}`;
          } else {
            el.innerHTML = `<div class="bad">✗ ${esc(data.error || "Ошибка разбора")}</div>`;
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
    <div class="field-row"><div class="flabel">URL</div><div class="fcontrol"><input type="text" data-field="url" value="${esc(f.url)}" placeholder="https://example.com/sub/… или путь к файлу" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">Название</div><div class="fcontrol"><input type="text" data-field="name" value="${esc(f.name)}" placeholder="Необязательно" style="width:min(300px,100%)"></div></div>
    <div class="hint">Поддерживаются форматы: base64-список ссылок, открытый список vless:// vmess:// trojan:// ss://, JSON (Xray/Happ), локальный файл.</div>
  `;
  const foot = `<button class="btn" data-action="modal-close">Отмена</button><button class="btn primary" data-action="sub-add">Добавить</button>`;
  return modalShell("Добавить подписку", body, foot, "medium");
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
        ? `<button class="btn small danger" data-action="sub-member-disconnect" data-value="${esc(p.id)}">Отключить</button>`
        : `<button class="btn small primary" data-action="sub-member-connect" data-value="${esc(p.id)}" ${p.status === "connecting" ? "disabled" : ""}>${p.status === "connecting" ? "…" : "Подключить"}</button>`;
      return `<div class="member-row ${isSel ? "selected" : ""}">
        <span class="status-icon">${statusIcon(p.status)}</span>
        <div class="member-info"><div class="member-name">${esc(p.name)}</div><div class="member-ep">${esc(p.summary || "")}</div></div>
        <button class="btn small" data-action="sub-member-select" data-value="${esc(p.id)}">Выбрать</button>
        ${act}
      </div>`;
    }).join("");
    items += `<div class="sub-item">
      <div class="sub-head">
        <span class="sub-name">${esc(sub.name)}</span>
        <span class="badge">${sub.count} серв.</span>
        ${sub.fetching ? `<span class="hint">обновление…</span>` : ""}
      </div>
      <div class="sub-meta">${esc(sub.url)}</div>
      <div class="sub-meta">Обновлено: ${esc(formatTime(sub.lastUpdated))}</div>
      ${sub.lastError ? `<div class="sub-error">${esc(sub.lastError)}</div>` : ""}
      ${members.length ? `<div class="sub-members">${memberRows}</div>` : `<div class="hint" style="margin-top:6px">Серверы ещё не загружены.</div>`}
      <div class="sub-actions">
        <button class="btn small" data-action="sub-refresh" data-value="${esc(sub.id)}" ${sub.fetching ? "disabled" : ""}>Обновить</button>
        <label class="check-label"><input type="checkbox" data-action="sub-auto" data-value="${esc(sub.id)}" ${sub.autoUpdate ? "checked" : ""}> Автообновление</label>
        <button class="btn small danger" data-action="sub-delete" data-value="${esc(sub.id)}">Удалить</button>
      </div>
    </div>`;
  }
  const body = `
    <div class="field-row"><div class="flabel">Новая</div><div class="fcontrol" style="display:flex;gap:6px;flex-wrap:wrap">
      <input type="text" data-field="url" value="${esc(f.url || "")}" placeholder="https://…/sub или путь к файлу" style="flex:1 1 220px">
      <input type="text" data-field="name" value="${esc(f.name || "")}" placeholder="Название" style="width:140px">
      <button class="btn primary small" data-action="sub-add">Добавить</button>
    </div></div>
    <div style="display:flex;gap:8px;align-items:center;margin:6px 0 10px">
      <button class="btn small" data-action="sub-refresh-all" ${state.subscriptionBusy ? "disabled" : ""}>Обновить все</button>
      <span class="hint">Автообновление — при запуске и каждые 6 часов. Выбор сервера и подключение — прямо здесь.</span>
    </div>
    ${items || `<div class="hint">Подписок пока нет.</div>`}
  `;
  return modalShell("Подписки", body, "", "wide");
}

/* --- маршруты --- */

function renderRoutesModal() {
  const plan = state.plan || { rows: [], conflicts: [], idle: [] };
  const rows = (plan.rows || []).map((r) => `<tr>
    <td class="mono">${esc(r.prefix)}</td>
    <td>${esc(r.profileName)}</td>
    <td>${esc(r.engine === "xray" ? "Xray" : r.engine === "amneziawg" ? "AmneziaWG" : "WireGuard")}</td>
    <td>${r.isDefault ? `<span class="badge primary">по умолчанию</span>` : ""}</td>
  </tr>`).join("");
  const conflicts = (plan.conflicts || []).map((c) => `<li><span class="mono">${esc(c.prefix)}</span>: «${esc(c.winnerName)}» перекрывает «${esc(c.loserName)}»</li>`).join("");
  const wsl = state.wsl || {};
  const body = `
    <div class="group-title">Единый план маршрутов${plan.fullCover ? " — полное покрытие" : ""}</div>
    ${plan.primaryName ? `<div class="hint" style="margin-bottom:6px">Основной туннель: <b>${esc(plan.primaryName)}</b> · DNS: <span class="mono">${esc((state.dns || []).join(", ") || "—")}</span></div>` : `<div class="hint" style="margin-bottom:6px">Нет активных туннелей.</div>`}
    ${rows ? `<table class="route-table"><thead><tr><th>Префикс</th><th>Профиль</th><th>Движок</th><th>Роль</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="hint">Маршруты не назначены.</div>`}
    ${conflicts ? `<div class="group-title" style="margin-top:12px">Конфликты</div><ul class="warn-list">${conflicts}</ul>` : ""}
    ${(plan.idle || []).length ? `<div class="hint" style="margin-top:8px">Без трафика (все маршруты перекрыты): ${esc(plan.idle.join(", "))}</div>` : ""}
    <div class="group-title" style="margin-top:14px">WSL2</div>
    <div class="preview-box">
      <div>${wsl.present ? "WSL обнаружен" : "WSL не обнаружен"}${wsl.adapter ? ` · адаптер: <span class="mono">${esc(wsl.adapter)}</span>` : ""}${wsl.hostIp ? ` · IP хоста: <span class="mono">${esc(wsl.hostIp)}</span>` : ""}</div>
      ${(wsl.distros || []).length ? `<div class="hint">Дистрибутивы: ${esc(wsl.distros.join(", "))}</div>` : ""}
      ${wsl.note ? `<div class="hint" style="margin-top:4px">${esc(wsl.note)}</div>` : ""}
      <div style="margin-top:6px"><button class="btn small" data-action="wsl-check">Проверить WSL</button></div>
    </div>
  `;
  return modalShell("Маршруты и DNS", body, `<button class="btn small" data-action="routes-refresh">Обновить снимок сети</button>`, "wide");
}

/* --- движки --- */

function renderEnginesModal() {
  const engines = state.engines || [];
  const items = engines.map((e) => `
    <div class="engine-item">
      <div class="engine-head">
        <span class="engine-name">${esc(e.title)}</span>
        ${e.version ? `<span class="hint">${esc(e.version)}</span>` : ""}
        <span class="badge ${e.ready ? "primary" : ""}">${e.ready ? "готов" : "не найден"}</span>
      </div>
      ${e.path ? `<div class="engine-path mono">${esc(e.path)}</div>` : ""}
      <div class="engine-note">${esc(e.note || "")}</div>
      <div class="sub-actions">
        ${e.component === "xray" ? `<button class="btn small" data-action="engine-update" data-value="xray">Обновить по манифесту</button>` : ""}
        ${e.component === "xray" ? `<button class="btn small" data-action="engine-install-file" data-value="xray">Установить из ZIP…</button>` : ""}
      </div>
    </div>`).join("");
  const body = `
    <div style="display:flex;gap:8px;align-items:center;margin-bottom:10px;flex-wrap:wrap">
      <button class="btn small" data-action="engines-check" ${state.updateBusy ? "disabled" : ""}>Проверить обновления</button>
      <span class="hint">${esc(state.updateStatus || "Манифест: настраивается в «Kill Switch и WSL».")}</span>
    </div>
    ${items}
  `;
  return modalShell("Движки и обновления", body, "", "wide");
}

/* --- настройки --- */

function renderSettingsModal() {
  const f = modal.form;
  const wsl = state.wsl || {};
  const body = `
    <div class="field-row"><div class="flabel">Права</div><div class="fcontrol">${state.admin ? `<span class="status-line ok">Администратор</span>` : `<span class="status-line warn">Без прав администратора — подключение недоступно</span>`}</div></div>
    ${state.platformNote ? `<div class="field-row"><div class="flabel"></div><div class="fcontrol hint">${esc(state.platformNote)}</div></div>` : ""}
    <div class="field-row"><div class="flabel">Kill Switch</div><div class="fcontrol"><label class="check-label"><input type="checkbox" data-field="killSwitch" ${f.killSwitch ? "checked" : ""}> Блокировать трафик вне туннеля при полном покрытии</label>
      <div class="hint check-hint">${state.killSwitchActive ? "Сейчас активен" : "Не активен"}${state.killSwitchError ? ` · ошибка: ${esc(state.killSwitchError)}` : ""}</div>
    </div></div>
    <div class="field-row"><div class="flabel">Манифест</div><div class="fcontrol"><input type="text" data-field="manifestUrl" value="${esc(f.manifestUrl)}" placeholder="https://…/manifest.json или путь к файлу" style="width:100%"></div></div>
    <div class="field-row"><div class="flabel">WSL2</div><div class="fcontrol">
      <div class="preview-box">
        <div>${wsl.present ? "WSL обнаружен" : "WSL не обнаружен"}${wsl.adapter ? ` · адаптер: <span class="mono">${esc(wsl.adapter)}</span>` : ""}${wsl.hostIp ? ` · IP хоста: <span class="mono">${esc(wsl.hostIp)}</span>` : ""}</div>
        ${(wsl.distros || []).length ? `<div class="hint">Дистрибутивы: ${esc(wsl.distros.join(", "))}</div>` : ""}
        ${wsl.note ? `<div class="hint" style="margin-top:4px">${esc(wsl.note)}</div>` : ""}
      </div>
    </div></div>
    <div class="field-row"><div class="flabel"></div><div class="fcontrol"><button class="btn small danger" data-action="disconnect-all" ${state.connectedAny ? "" : "disabled"}>Отключить все туннели</button></div></div>
  `;
  const foot = `<button class="btn" data-action="modal-close">Закрыть</button><button class="btn primary" data-action="settings-save">Сохранить</button>`;
  return modalShell("Kill Switch и WSL", body, foot, "medium");
}

function renderConfirmModal() {
  const body = `<div style="white-space:pre-wrap">${esc(modal.text)}</div>`;
  const foot = `<button class="btn" data-action="modal-close">Отмена</button><button class="btn danger" data-action="confirm-ok">${esc(modal.okText || "Удалить")}</button>`;
  return modalShell(modal.title, body, foot, "narrow");
}

/* ---------- Состояние и события ---------- */

function applyState(st) {
  state = st;
  renderList();
  renderDetails();
  renderLogs();
  if (modal) renderModal(false);
  if (st.toast && st.toast.id && st.toast.id !== lastToastId) {
    lastToastId = st.toast.id;
    showToast(st.toast);
  }
}

function showToast(t) {
  const root = $("#toast-root");
  const el = document.createElement("div");
  el.className = "toast " + (t.kind || "info");
  el.textContent = t.text;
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
    <button class="menu-item" data-action="${connected ? "ctx-disconnect" : "ctx-connect"}">${connected ? "Отключить" : "Подключить"}</button>
    <button class="menu-item" data-action="ctx-edit">Редактировать</button>
    <div class="menu-sep"></div>
    <button class="menu-item danger" data-action="ctx-delete">Удалить</button>`;
  m.style.left = Math.min(x, window.innerWidth - 210) + "px";
  m.style.top = Math.min(y, window.innerHeight - 120) + "px";
  m.classList.remove("hidden");
}

async function doAction(action, value, el) {
  switch (action) {
    case "tab":
      activeTab = value;
      document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t.dataset.tab === value));
      $("#view-tunnels").classList.toggle("hidden", value !== "tunnels");
      $("#view-logs").classList.toggle("hidden", value !== "logs");
      break;
    case "toggle-add-menu": {
      const menu = $("#add-menu");
      const btn = el;
      const open = menu.classList.toggle("hidden") === false;
      btn.classList.toggle("open", open);
      if (open) {
        const r = btn.getBoundingClientRect();
        menu.style.left = Math.max(8, r.left) + "px";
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
      if (!p) { showToast({ kind: "warning", text: "Сначала выберите туннель" }); break; }
      openEditor("edit", p);
      break;
    }
    case "open-editor-new":
      openEditor("new", null);
      break;
    case "delete-selected": {
      const p = state && (state.profiles || []).find((x) => x.id === state.selectedId);
      if (!p) break;
      openModal({ type: "confirm", title: "Удалить туннель", text: `Удалить «${p.name}»? Конфигурация профиля будет удалена.`, onOk: () => { call("DeleteProfile", p.id); } });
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
      try { await navigator.clipboard.writeText(text); showToast({ kind: "success", text: "Журнал скопирован" }); } catch (e) { showToast({ kind: "warning", text: "Не удалось скопировать" }); }
      break;
    }
    case "sub-add": {
      const f = modal && modal.form;
      if (!f || !f.url.trim()) { showToast({ kind: "warning", text: "Укажите URL подписки" }); break; }
      call("AddSubscription", f.url.trim(), (f.name || "").trim());
      if (modal && modal.type === "subscription-add") closeModal();
      else if (modal && modal.type === "subscriptions") { modal.form.url = ""; modal.form.name = ""; renderModal(true); showToast({ kind: "info", text: "Подписка добавляется…" }); }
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
      openModal({ type: "confirm", title: "Удалить подписку", text: `Удалить подписку «${sub ? sub.name : value}» и все её серверы?`, onOk: () => { call("DeleteSubscription", value); setTimeout(() => openModal({ type: "subscriptions", form: { url: "", name: "" } }), 150); } });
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
        const path = await wails.Dialogs.OpenFile({ Title: "Выберите ZIP-архив движка", Filters: [{ DisplayName: "ZIP-архив", Pattern: "*.zip" }] });
        if (path) call("InstallArchivePath", value, path);
      } catch (e) { showToast({ kind: "warning", text: "Диалог файла недоступен" }); }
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
      if (cp) openModal({ type: "confirm", title: "Удалить туннель", text: `Удалить «${cp.name}»? Конфигурация профиля будет удалена.`, onOk: () => { call("DeleteProfile", cp.id); } });
      break;
    }
    case "settings-save": {
      if (!modal) break;
      const f = modal.form;
      call("SetSettings", !!f.killSwitch, (f.manifestUrl || "").trim());
      showToast({ kind: "success", text: "Настройки сохранены" });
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
    dnsOverride: (p.dnsOverride || []).join(", "),
    dnsDomains: (p.dnsDomains || []).join(", "),
  } : { name: "", engine: "auto", priority: "1", raw: "", routeOverride: "", dnsOverride: "", dnsDomains: "" };
  openModal({ type: "editor", mode, id: p ? p.id : "", form, preview: null });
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
    dnsOverride: splitList(f.dnsOverride),
    dnsDomains: splitList(f.dnsDomains),
  };
  if (!req.name) { showToast({ kind: "warning", text: "Укажите имя туннеля" }); return; }
  call("SaveProfile", req);
  closeModal();
}

async function importFileDialog() {
  try {
    const path = await wails.Dialogs.OpenFile({
      Title: "Импорт конфигурации",
      Filters: [
        { DisplayName: "Конфигурации", Pattern: "*.conf;*.json;*.txt;*.wg;*.awg;*.yaml;*.yml" },
        { DisplayName: "Все файлы", Pattern: "*.*" },
      ],
    });
    if (path) call("ImportFile", path, "");
  } catch (e) {
    showToast({ kind: "warning", text: "Диалог файла недоступен" });
  }
}

/* ---------- Делегирование событий ---------- */

document.addEventListener("click", (ev) => {
  const cmenu = $("#context-menu");
  if (!cmenu.classList.contains("hidden") && !ev.target.closest("#context-menu")) hideContextMenu();
  const menu = $("#add-menu");
  if (!menu.classList.contains("hidden") && !ev.target.closest("#add-menu") && !ev.target.closest('[data-action="toggle-add-menu"]')) {
    menu.classList.add("hidden");
    const b = document.querySelector('[data-action="toggle-add-menu"]');
    if (b) b.classList.remove("open");
  }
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
  const t = ev.target;
  if (t.dataset && t.dataset.action === "sub-auto") {
    call("SetSubscriptionAutoUpdate", t.dataset.value, t.checked);
    return;
  }
  if (t.dataset && t.dataset.field && modal && modal.type === "editor") {
    if (t.dataset.field === "engine") {
      modal.form.engine = t.value;
      requestPreview();
    }
    return;
  }
});

document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (!modal) return;
  if (t.dataset && t.dataset.field) {
    const field = t.dataset.field;
    if (modal.type === "editor") {
      if (field === "raw") {
        modal.form.raw = t.value;
        updateEditorHighlight();
      } else if (t.type === "checkbox") {
        modal.form[field] = t.checked;
      } else {
        modal.form[field] = t.value;
      }
      if (field === "raw" || field === "engine") requestPreview();
    } else if (modal.form) {
      modal.form[field] = t.type === "checkbox" ? t.checked : t.value;
    }
  }
});

document.addEventListener("scroll", (ev) => {
  const t = ev.target;
  if (t && t.id === "editor-ta") {
    const hl = $("#editor-hl");
    if (hl) {
      hl.parentElement.scrollTop = t.scrollTop;
      hl.parentElement.scrollLeft = t.scrollLeft;
    }
  }
}, true);

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") {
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

start();
