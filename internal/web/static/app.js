"use strict";

// 설정 화면. 화면의 값이 원본이고, 바꿀 때마다 서버에 저장한다.
// 서버 응답으로 입력칸을 다시 채우지 않는다 — 한글을 조합하는 중인 칸이 흔들리지 않게.

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const PALETTE = ["#ff8800", "#00aa55", "#663399", "#99cc00", "#cc0066", "#0099cc", "#996633", "#ffccdd"];
const PING_MS = 30000;

let state = null; // /api/state 응답. state.config는 마지막으로 저장된 설정
let lang = "en";
let installed = []; // 이 PC에 설치된 프린터
let printersLoaded = false;
let saving = false;
let again = false;
let dirty = false;
let force = false;
let timer = null;
let readOnly = false;
let offline = false;
let lastErrors = [];
let lastStatus = null;
let notices = [];
let lastPreview = "";
let lastEstimate = null;
let previewTimer = null;
let removing = null;
let prints = {}; // 프린터 ID별 마지막 "지금 인쇄"
let printPoll = null;
let uid = 0;

// ── 번역 ──

function t(key, args) {
  const table = (window.I18N && window.I18N[lang]) || {};
  let s = Object.prototype.hasOwnProperty.call(table, key) ? table[key] : key;
  if (args) {
    let i = 0;
    s = s.replace(/%[ds]/g, () => String(args[i++]));
  }
  return s;
}

function translate(root = document) {
  for (const el of $$("[data-t]", root)) {
    if (!el.dataset.t) el.dataset.t = el.textContent.trim();
    el.textContent = t(el.dataset.t);
  }
  for (const el of $$("*", root)) {
    for (const a of Array.from(el.attributes)) {
      if (a.name.startsWith("data-t-")) el.setAttribute(a.name.slice(7), t(a.value));
    }
  }
}

function resolveLang(setting) {
  if (setting === "en" || setting === "ko") return setting;
  for (const l of navigator.languages || [navigator.language || "en"]) {
    const p = l.toLowerCase().slice(0, 2);
    if (p === "ko" || p === "en") return p;
  }
  return "en";
}

function applyLang() {
  lang = resolveLang($("#language").value);
  document.documentElement.lang = lang;
  translate();
  for (const li of $$("#printers > li")) {
    labelAutoPaper(li);
    fillTargets(li);
  }
  renderStatus();
  renderErrors();
  renderNotices();
  renderEstimate();
  renderPrints();
  renderHistory();
  $("#versionLine").textContent = t("Version %s", [state.version]);
}

// ── 상태 줄·알림 ──

function setStatus(key, args) {
  lastStatus = key ? { key, args } : null;
  renderStatus();
}

function renderStatus() {
  $("#status").textContent = lastStatus ? t(lastStatus.key, lastStatus.args) : "";
}

function setOffline() {
  offline = true;
  setStatus("Cannot reach PrinterCleaner. Open the settings again from PrinterCleaner.");
}

function addNotice(n) {
  notices = notices.filter((x) => x.id !== n.id);
  notices.push(n);
  renderNotices();
}

function removeNotice(id) {
  notices = notices.filter((x) => x.id !== id);
  renderNotices();
}

function renderNotices() {
  const box = $("#notices");
  box.replaceChildren();
  for (const n of notices) {
    const div = document.createElement("div");
    div.className = "notice";
    div.setAttribute("role", "alert");
    div.dataset.notice = n.id;
    const p = document.createElement("p");
    p.textContent = t(n.key, n.args);
    const row = document.createElement("div");
    row.className = "row";
    for (const a of n.actions || []) row.append(button(t(a.key), a.fn));
    if (n.closable !== false) row.append(button(t("Close"), () => removeNotice(n.id)));
    div.append(p, row);
    box.append(div);
  }
}

function button(text, fn) {
  const b = document.createElement("button");
  b.type = "button";
  b.textContent = text;
  b.addEventListener("click", fn);
  return b;
}

function showLoadNotice(n) {
  const kept = (n.preserved || []).join(", ");
  if (n.kind === "restored") {
    addNotice({ id: "load", key: "The settings file was damaged, so the last good copy was restored. The damaged file was kept: %s", args: [kept] });
  } else if (n.kind === "reset") {
    addNotice({ id: "load", key: "The settings file was damaged and no good copy was found, so the default settings are used. The damaged file was kept: %s", args: [kept] });
  } else if (n.kind === "newer") {
    addNotice({ id: "load", key: "These settings were saved by a newer version of PrinterCleaner, so they can only be viewed here. Update PrinterCleaner to change them.", closable: false });
  }
}

function showConflict() {
  if (notices.some((n) => n.id === "conflict")) return;
  addNotice({
    id: "conflict",
    key: "Another program changed the settings file. Load the file to see its settings, or keep the values on this page.",
    closable: false,
    actions: [
      { key: "Load the file", fn: reloadFromFile },
      { key: "Keep this page", fn: keepThisPage },
    ],
  });
}

async function reloadFromFile() {
  try {
    const r = await fetch("/api/reload", { method: "POST" });
    if (!r.ok) throw new Error(String(r.status));
    state = await r.json();
  } catch {
    setOffline();
    return;
  }
  removeNotice("conflict");
  dirty = false;
  clearTimeout(timer);
  timer = null;
  $("#language").value = state.config.general.language;
  fillForm(state.config);
  lastErrors = [];
  applyLang();
  if (state.notice) showLoadNotice(state.notice);
  setReadOnly(state.readOnly);
  setStatus("Loaded the settings file.");
  schedulePreview();
}

function keepThisPage() {
  removeNotice("conflict");
  force = true;
  save();
}

// ── 화면 ↔ 설정 ──

function getPath(obj, path) {
  return path.split(".").reduce((o, k) => (o == null ? undefined : o[k]), obj);
}

function setPath(obj, path, v) {
  const keys = path.split(".");
  let o = obj;
  for (const k of keys.slice(0, -1)) o = o[k];
  o[keys[keys.length - 1]] = v;
}

// toInt는 정수가 아니면 -1(범위 밖)로 보내 서버가 그 칸에 오류를 표시하게 한다.
function toInt(s) {
  const n = Number(s);
  return String(s).trim() !== "" && Number.isInteger(n) ? n : -1;
}

function fillForm(cfg) {
  for (const el of $$("#main [data-path]")) {
    const v = getPath(cfg, el.dataset.path);
    if (el.type === "checkbox") el.checked = !!v;
    else if (el.type === "radio") el.checked = el.value === v;
    else el.value = v == null ? "" : v;
  }
  for (const cb of $$("#weekdays input")) cb.checked = cfg.schedule.weekdays.includes(cb.value);
  $("#printers").replaceChildren(...cfg.printers.map(printerCard));
  $("#noPrinters").hidden = cfg.printers.length > 0;
  renderPrints();
  $("#extraColors").replaceChildren(...cfg.chart.extraColors.map(colorItem));
  syncChartUI();
}

function readForm() {
  const cfg = structuredClone(state.config);
  for (const el of $$("#main [data-path]")) {
    if (el.type === "radio") {
      if (el.checked) setPath(cfg, el.dataset.path, el.value);
      continue;
    }
    let v = el.type === "checkbox" ? el.checked : el.value;
    if ("int" in el.dataset) v = toInt(v);
    setPath(cfg, el.dataset.path, v);
  }
  cfg.schedule.weekdays = $$("#weekdays input").filter((c) => c.checked).map((c) => c.value);
  cfg.printers = $$("#printers > li").map(readPrinter);
  cfg.chart.extraColors = $$("#extraColors input").map((i) => i.value.toUpperCase());
  return cfg;
}

// ── 프린터 ──

function field(li, name) {
  return $(`[data-field="${name}"]`, li);
}

function printerCard(p) {
  const li = $("#printerTemplate").content.firstElementChild.cloneNode(true);
  li.dataset.id = p.id;
  translate(li);
  for (const el of $$("[data-field]", li)) el.id = "f" + ++uid;
  for (const lab of $$("label[data-for]", li)) lab.htmlFor = field(li, lab.dataset.for).id;

  const route = field(li, "route");
  const allowed = state.platform === "windows" ? ["spooler", "ipp"] : ["cups", "ipp"];
  for (const o of Array.from(route.options)) {
    if (!allowed.includes(o.value) && o.value !== p.route) o.remove();
  }
  field(li, "name").value = p.name;
  route.value = p.route;
  li.dataset.spooler = p.route === "spooler" ? p.target : "";
  $('input[data-field="target"]', li).value = p.route === "spooler" ? "" : p.target;
  field(li, "paperSize").value = p.paperSize;
  field(li, "mediaType").value = p.mediaType;
  field(li, "quality").value = p.quality;
  field(li, "queueTimeoutMinutes").value = p.queueTimeoutMinutes;
  const qt = field(li, "queueTimeoutMinutes");
  qt.min = state.limits.queueTimeout[0];
  qt.max = state.limits.queueTimeout[1];
  labelAutoPaper(li);
  fillTargets(li);
  updatePrinterUI(li);
  renderLastSent(li);
  return li;
}

function labelAutoPaper(li) {
  const name = state.defaultPaper === "letter" ? "Letter" : "A4";
  $('[data-field="paperSize"] option[value="auto"]', li).textContent = t("Automatic (%s)", [name]);
}

// fillTargets는 설치된 프린터 목록을 고르는 칸에 채운다. 지금 값이 목록에 없어도 지우지 않고 남긴다.
function fillTargets(li) {
  const sel = $('select[data-field="target"]', li);
  const cur = li.dataset.spooler;
  const opts = [];
  if (!cur) opts.push(new Option(t("Choose a printer"), ""));
  for (const p of installed) opts.push(new Option(p.name, p.name));
  if (cur && !installed.some((p) => p.name === cur)) {
    opts.push(new Option(printersLoaded ? cur + " " + t("(not found on this computer)") : cur, cur));
  }
  sel.replaceChildren(...opts);
  sel.value = cur || "";
}

function updatePrinterUI(li) {
  const route = field(li, "route").value;
  const sel = $('select[data-field="target"]', li);
  const text = $('input[data-field="target"]', li);
  sel.hidden = route !== "spooler";
  text.hidden = route === "spooler";
  text.placeholder = route === "ipp" ? "ipp://192.168.0.10/ipp/print" : t("Queue name");
  $('label[data-for="target"]', li).htmlFor = route === "spooler" ? sel.id : text.id;
  $('[data-route="ipp"]', li).hidden = route !== "ipp";
  $('[data-show="photo"]', li).hidden = field(li, "mediaType").value !== "photo";
  const supported = canPrint(li);
  $("[data-print-unsupported]", li).hidden = supported;
  const p = prints[li.dataset.id];
  $(".print-now", li).disabled = !supported || readOnly || (p && p.state === "printing");
  const tools = $(".open-tools", li);
  tools.hidden = !supported;
  tools.disabled = readOnly;
  const page = webPage(li);
  const link = $(".web-page", li);
  link.hidden = !page;
  if (page) link.href = page;
  else link.removeAttribute("href");
}

// ── 프린터 관리 ──

// webPage는 프린터 웹 페이지 주소다. IPP 주소면 그 호스트, 설치된 프린터면 포트에서 찾은 주소. 모르면 빈 값이다.
function webPage(li) {
  const route = field(li, "route").value;
  if (route === "spooler") {
    const p = installed.find((x) => x.name === $('select[data-field="target"]', li).value);
    return (p && p.webPage) || "";
  }
  if (route !== "ipp") return "";
  try {
    const u = new URL($('input[data-field="target"]', li).value.trim());
    if (!["ipp:", "ipps:", "http:", "https:"].includes(u.protocol) || !u.hostname) return "";
    const secure = u.protocol === "ipps:" || u.protocol === "https:";
    return (secure ? "https://" : "http://") + u.hostname + "/";
  } catch {
    return "";
  }
}

let toolMessages = {}; // 프린터 ID별 "프린터 관리 열기" 결과

async function openTools(li) {
  const id = li.dataset.id;
  await settle();
  let msg;
  try {
    const r = await fetch("/api/printers/" + encodeURIComponent(id) + "/preferences", { method: "POST" });
    const b = await r.json();
    msg = { opened: { key: "The printer tools window has opened. If you do not see it, look for it on the taskbar." },
      notFound: { key: "This printer was not found on this computer." },
      notSaved: { key: "Fix this printer's settings first, then try again." },
    }[b.status] || { key: "Could not open the printer tools: %s", args: [b.message || b.status] };
  } catch {
    setOffline();
    return;
  }
  toolMessages[id] = msg;
  renderPrints();
}

// ── 지금 인쇄 ──

// canPrint는 이 버전이 그 연결 방법으로 인쇄할 수 있는지다(지금은 Windows에 설치된 프린터만).
function canPrint(li) {
  return state.platform === "windows" && field(li, "route").value === "spooler";
}

// settle은 아직 보내지 않았거나 보내는 중인 저장이 끝날 때까지 기다린다. 인쇄는 저장된 설정으로 한다.
async function settle() {
  if (timer !== null) await save();
  while (saving) await new Promise((r) => setTimeout(r, 50));
}

async function printNow(li) {
  const id = li.dataset.id;
  $(".print-now", li).disabled = true;
  await settle();
  try {
    const r = await fetch("/api/print", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ printerId: id }),
    });
    const b = await r.json();
    if (r.status === 404) prints[id] = { state: "notSaved" };
    else if (r.ok) prints[id] = b;
    else if (r.status !== 409) prints[id] = { state: "failed", detail: b.message || String(r.status) };
  } catch {
    setOffline();
  }
  refreshPrints();
}

async function refreshPrints() {
  clearTimeout(printPoll);
  try {
    const r = await fetch("/api/prints");
    const b = await r.json();
    for (const p of b.prints) prints[p.printerId] = p;
  } catch {
    setOffline();
  }
  renderPrints();
  if (Object.values(prints).some((p) => p.state === "printing")) printPoll = setTimeout(refreshPrints, 2000);
  else loadHistory();
}

function renderPrints() {
  for (const li of $$("#printers > li")) {
    $("[data-print-status]", li).textContent = printText(prints[li.dataset.id]);
    const m = toolMessages[li.dataset.id];
    $("[data-tools-status]", li).textContent = m ? t(m.key, m.args) : "";
    updatePrinterUI(li);
  }
}

function printText(p) {
  if (!p) return "";
  const at = p.ended ? new Date(p.ended).toLocaleTimeString(lang, { hour: "2-digit", minute: "2-digit" }) : "";
  switch (p.state) {
    case "printing":
      return queueText(p.detail);
    case "sent":
      return t("Sent to the printer at %s.", [at]);
    case "timedOut":
      return t("Cancelled at %s because it waited in the print queue longer than %d minutes.", [at, p.timeoutMinutes]);
    case "cancelled":
      return t("The print was cancelled at %s.", [at]);
    case "failed":
      return t("Could not print: %s", [p.detail]);
    case "notSaved":
      return t("Fix this printer's settings first, then try again.");
  }
  return "";
}

function queueText(detail) {
  switch (detail) {
    case "waiting":
      return t("Waiting in the print queue…");
    case "printing":
      return t("Printing…");
    case "offline":
      return t("The printer is off or not connected. Waiting…");
    case "paperOut":
      return t("The printer is out of paper. Waiting…");
    case "error":
      return t("The printer is off or has a problem. Waiting…");
    case "paused":
      return t("The print job is paused. Waiting…");
    case "attention":
      return t("The printer needs attention. Waiting…");
  }
  return t("Sending to the printer…");
}

function readPrinter(li) {
  const route = field(li, "route").value;
  const target = route === "spooler" ? $('select[data-field="target"]', li).value : $('input[data-field="target"]', li).value.trim();
  return {
    id: li.dataset.id,
    name: field(li, "name").value,
    route,
    target,
    paperSize: field(li, "paperSize").value,
    mediaType: field(li, "mediaType").value,
    quality: field(li, "quality").value,
    queueTimeoutMinutes: toInt(field(li, "queueTimeoutMinutes").value),
  };
}

function newID() {
  const b = new Uint8Array(6);
  crypto.getRandomValues(b);
  return "p-" + Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}

function addPrinter() {
  const used = new Set($$("#printers > li").map((li) => readPrinter(li).target));
  const route = state.platform === "windows" ? "spooler" : "ipp";
  let target = "";
  if (route === "spooler") {
    const pick = installed.find((p) => p.default && !used.has(p.name)) || installed.find((p) => !used.has(p.name));
    if (pick) target = pick.name;
  }
  const li = printerCard({
    id: newID(), name: target, route, target,
    paperSize: "auto", mediaType: "plain", quality: "normal", queueTimeoutMinutes: 30,
  });
  $("#printers").append(li);
  $("#noPrinters").hidden = true;
  field(li, "name").focus();
  changed(0);
}

async function loadPrinters() {
  try {
    const r = await fetch("/api/printers");
    const b = await r.json();
    if (!r.ok) throw new Error(b.message || String(r.status));
    installed = b.printers;
    printersLoaded = true;
  } catch (e) {
    addNotice({ id: "printers", key: "Could not read the printers installed on this computer: %s", args: [e.message] });
  }
  for (const li of $$("#printers > li")) {
    fillTargets(li);
    updatePrinterUI(li); // 설치된 프린터의 웹 페이지는 목록을 받은 뒤에야 안다
  }
}

// ── 추가 색 ──

function colorItem(hex) {
  const li = $("#colorTemplate").content.firstElementChild.cloneNode(true);
  translate(li);
  $("input", li).value = hex.toLowerCase();
  return li;
}

function addColor() {
  const used = new Set($$("#extraColors input").map((i) => i.value.toLowerCase()));
  const hex = PALETTE.find((c) => !used.has(c)) || "#808080";
  const li = colorItem(hex);
  $("#extraColors").append(li);
  syncChartUI();
  $("input", li).focus();
  changed(0);
}

function syncChartUI() {
  const mono = $('input[name="preset"][value="mono"]').checked;
  $("#extraColorsBox").disabled = mono || readOnly;
  $("#addColor").disabled = mono || readOnly || $$("#extraColors > li").length >= state.limits.extraColors;
}

// ── 오류 표시 ──

const tail = /(\[\d+\]|\.[^.[\]]+)$/;

function errorBox(fieldPath) {
  let m = fieldPath.match(/^printers\[(\d+)\]\.(\w+)/);
  if (m) {
    const li = $$("#printers > li")[Number(m[1])];
    return li ? $(`[data-err=".${m[2]}"]`, li) || $('[data-err=".target"]', li) : null;
  }
  m = fieldPath.match(/^chart\.extraColors\[(\d+)\]/);
  if (m) {
    const li = $$("#extraColors > li")[Number(m[1])];
    return li ? $(".error", li) : null;
  }
  for (let f = fieldPath; f; f = f.replace(tail, "")) {
    const box = $(`[data-err="${f}"]`);
    if (box) return box;
    if (!tail.test(f)) break;
  }
  return null;
}

function renderErrors() {
  for (const p of $$("#main .error")) p.textContent = "";
  for (const el of $$("[aria-invalid]")) {
    el.removeAttribute("aria-invalid");
    el.removeAttribute("aria-describedby");
  }
  const other = [];
  for (const e of lastErrors) {
    const msg = t(e.format, e.args);
    const box = errorBox(e.field);
    if (!box) {
      other.push(e.field + ": " + msg);
      continue;
    }
    box.textContent = box.textContent ? box.textContent + " " + msg : msg;
    if (!box.id) box.id = "e" + ++uid;
    const input = $("input:not([hidden]), select:not([hidden])", box.closest(".field, .color") || box.parentElement);
    if (input) {
      input.setAttribute("aria-invalid", "true");
      input.setAttribute("aria-describedby", box.id);
    }
  }
  $("#otherErrors").textContent = other.join(" ");
}

// ── 저장 ──

function changed(delay) {
  if (readOnly) return;
  dirty = true;
  clearTimeout(timer);
  timer = setTimeout(save, delay);
  schedulePreview();
}

async function save() {
  clearTimeout(timer);
  timer = null;
  if (saving) {
    again = true;
    return;
  }
  saving = true;
  dirty = false;
  const useForce = force;
  force = false;
  setStatus("Saving…");
  try {
    const r = await fetch("/api/config" + (useForce ? "?force=1" : ""), {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(readForm()),
    });
    handleSave(await r.json());
  } catch {
    dirty = true;
    setOffline();
  } finally {
    saving = false;
    if (again) {
      again = false;
      save();
    }
  }
}

function handleSave(b) {
  offline = false;
  lastErrors = b.errors || [];
  renderErrors();
  if (b.saved) state.config = b.saved;
  switch (b.status) {
    case "saved":
      setStatus("Saved");
      break;
    case "partial":
      setStatus("Fix the marked items. Your other changes are saved.");
      break;
    case "invalid":
      setStatus("Fix the marked items to save them.");
      break;
    case "conflict":
      setStatus("Not saved: another program changed the settings file.");
      showConflict();
      break;
    case "readonly":
      setReadOnly(true);
      break;
    default:
      setStatus("Could not save: %s", [b.message || ""]);
  }
}

// flush는 창을 닫거나 다른 탭으로 갈 때 아직 보내지 않은 변경을 보낸다(창이 닫혀도 전송이 끝나게 keepalive).
function flush() {
  if (!dirty || readOnly || !state) return;
  clearTimeout(timer);
  timer = null;
  dirty = false;
  fetch("/api/config", {
    method: "PUT",
    keepalive: true,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(readForm()),
  }).catch(() => {});
}

function setReadOnly(on) {
  readOnly = on;
  for (const el of $$("#main input, #main select, #main button")) {
    if (el.id !== "previewPaper") el.disabled = on;
  }
  if (!on) {
    syncChartUI();
    renderPrints();
  }
  if (on) setStatus("View only");
}

// ── 미리보기 ──

function chartQuery() {
  const c = readForm().chart;
  const q = new URLSearchParams({
    preset: c.preset,
    ink: c.inkUsage,
    diag: c.diagnosticLines ? "1" : "0",
    date: c.dateLabel ? "1" : "0",
    paper: $("#previewPaper").value,
  });
  if (c.extraColors.length) q.set("extra", c.extraColors.join(","));
  return q.toString();
}

function schedulePreview() {
  clearTimeout(previewTimer);
  previewTimer = setTimeout(updatePreview, 250);
}

async function updatePreview() {
  const q = chartQuery();
  if (q === lastPreview) return;
  lastPreview = q;
  $("#savePdf").href = "/api/chart.pdf?" + q;
  $("#previewImage").src = "/api/chart.png?" + q;
  try {
    const r = await fetch("/api/estimate?" + q);
    lastEstimate = r.ok ? await r.json() : null;
  } catch {
    lastEstimate = null;
  }
  renderEstimate();
}

function renderEstimate() {
  const e = lastEstimate;
  const f = (v) => v.toFixed(1) + "%";
  $("#estimate").textContent = e
    ? t("Estimated ink: %s of the page (C %s, M %s, Y %s, K %s)", [f(e.total), f(e.c), f(e.m), f(e.y), f(e.k)])
    : t("Fix the marked items to see the preview.");
}

// ── 시작 ──

function bind() {
  const main = $("#main");
  main.addEventListener("input", (e) => {
    if (e.isComposing) return;
    const el = e.target;
    if (el.matches('input[type="text"], input[type="number"]')) changed(600);
    else if (el.matches('input[type="color"]')) changed(400);
    if (el.matches('input[data-field="target"]')) updatePrinterUI(el.closest("li")); // 웹 페이지 주소를 따라 바꾼다
  });
  main.addEventListener("compositionend", () => changed(600));
  main.addEventListener("change", (e) => {
    const el = e.target;
    if (el.id === "previewPaper") {
      updatePreview();
      return;
    }
    const li = el.closest("#printers > li");
    if (li && el.matches('[data-field="route"], [data-field="target"]')) {
      delete toolMessages[li.dataset.id]; // 다른 프린터의 "열었습니다"가 남지 않게
      $("[data-tools-status]", li).textContent = "";
    }
    if (li && el.matches('[data-field="route"], [data-field="mediaType"]')) updatePrinterUI(li);
    if (li && el.matches('select[data-field="target"]')) {
      li.dataset.spooler = el.value;
      const name = field(li, "name");
      if (!name.value) name.value = el.value;
      updatePrinterUI(li);
    }
    if (el.id === "language") applyLang();
    if (el.name === "preset") syncChartUI();
    changed(0);
  });
  main.addEventListener("click", (e) => {
    const ot = e.target.closest("button.open-tools");
    if (ot) {
      openTools(ot.closest("li"));
      return;
    }
    const pn = e.target.closest("button.print-now");
    if (pn) {
      printNow(pn.closest("li"));
      return;
    }
    const rm = e.target.closest("button.remove");
    if (!rm) return;
    const li = rm.closest("li");
    if (li.classList.contains("card")) {
      removing = li;
      $("#confirmRemove").showModal();
    } else {
      li.remove();
      syncChartUI();
      $("#addColor").focus();
      changed(0);
    }
  });
  $("#addPrinter").addEventListener("click", addPrinter);
  $("#addColor").addEventListener("click", addColor);
  $("#clearPause").addEventListener("click", () => {
    $("#pausedUntil").value = "";
    changed(0);
  });
  // 지우기는 단추를 누른 그 자리에서 한다. 창의 close 알림은 한 박자 늦게 와서,
  // Esc로 닫자마자 다시 연 창의 대상을 지워 버릴 수 있다.
  const dlg = $("#confirmRemove");
  for (const b of $$("[data-close]", dlg)) {
    b.addEventListener("click", () => {
      const li = b.dataset.close === "remove" ? removing : null;
      removing = null;
      dlg.close();
      if (!li) return;
      li.remove();
      $("#noPrinters").hidden = $$("#printers > li").length > 0;
      $("#addPrinter").focus();
      changed(0);
    });
  }
  addEventListener("pagehide", flush);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") flush();
  });
  setInterval(ping, PING_MS);
}

// ── 실행 기록 ──

let historyData = { entries: [], lastSent: {}, failing: {} };

async function loadHistory() {
  try {
    const r = await fetch("/api/history");
    if (!r.ok) return;
    historyData = await r.json();
  } catch {
    return;
  }
  renderHistory();
}

function fmtTime(iso) {
  return new Date(iso).toLocaleString(lang, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

function resultText(e) {
  switch (e.result) {
    case "sent":
      return t("Sent");
    case "timedOut":
      return t("Cancelled: waited too long in the print queue");
    case "cancelled":
      return t("Cancelled");
  }
  return e.detail ? t("Failed: %s", [e.detail]) : t("Failed");
}

function renderHistory() {
  const rows = historyData.entries.map((e) => {
    const row = document.createElement("tr");
    const how = e.trigger === "manual" ? t("Print now") : t("Scheduled");
    [fmtTime(e.time), e.printer, how, resultText(e)].forEach((text, i) => {
      const td = document.createElement("td");
      td.textContent = text;
      if (i === 3) td.className = "result-" + e.result;
      row.append(td);
    });
    return row;
  });
  $("#historyTable tbody").replaceChildren(...rows);
  $("#historyTable").hidden = rows.length === 0;
  $("#historyEmpty").hidden = rows.length > 0;
  for (const li of $$("#printers > li")) renderLastSent(li);
}

// renderLastSent는 카드의 마지막으로 보낸 때와, 잇달아 실패 중이면 그 경고(성공할 때까지 남는다)를 보인다.
function renderLastSent(li) {
  const at = historyData.lastSent[li.dataset.id];
  $("[data-last-sent]", li).textContent = at ? t("Last sent to the printer: %s", [fmtTime(at)]) : t("Not printed yet.");
  const f = (historyData.failing || {})[li.dataset.id];
  const warn = $("[data-failing]", li);
  warn.hidden = !f;
  warn.textContent = f ? t("Could not print %d times in a row. Last try: %s — %s", [f.streak, fmtTime(f.at), resultText(f)]) : "";
}

async function ping() {
  try {
    const r = await fetch("/api/ping");
    if (!r.ok) throw new Error(String(r.status));
    const b = await r.json();
    if (offline) {
      offline = false;
      setStatus(null);
    }
    if (b.changed && !saving) showConflict();
  } catch {
    setOffline();
  }
  loadHistory(); // 예약 인쇄는 화면 밖에서 일어나므로 신호 때마다 새로 읽는다
}

async function init() {
  try {
    const r = await fetch("/api/state");
    if (!r.ok) throw new Error(String(r.status));
    state = await r.json();
  } catch {
    setOffline();
    return;
  }
  const lim = state.limits;
  for (const [id, range] of [["intervalDays", lim.intervalDays], ["failureThreshold", lim.failureThreshold], ["historyKeep", lim.historyKeep]]) {
    $("#" + id).min = range[0];
    $("#" + id).max = range[1];
  }
  $("#configPath").textContent = state.configPath;
  $("#language").value = state.config.general.language;
  lang = resolveLang(state.config.general.language);
  translate();
  fillForm(state.config);
  const first = state.config.printers.find((p) => p.paperSize !== "auto");
  $("#previewPaper").value = first ? first.paperSize : state.defaultPaper;
  bind();
  applyLang();
  if (state.notice) showLoadNotice(state.notice);
  setReadOnly(state.readOnly);
  if (!state.readOnly) setStatus("Changes are saved automatically.");
  $("#main").hidden = false;
  loadPrinters();
  updatePreview();
  refreshPrints();
}

init();
