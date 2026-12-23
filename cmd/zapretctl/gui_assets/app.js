"use strict";

const $ = (id) => document.getElementById(id);

// Страница загружается через NavigateToString (data: URL, opaque origin),
// поэтому localStorage может быть недоступен — не даём ему уронить весь скрипт.
function readStoredSelected() {
  try { return localStorage.getItem("zapretctl.strategy") || ""; } catch (e) { return ""; }
}
function storeSelected(name) {
  try { localStorage.setItem("zapretctl.strategy", name); } catch (e) { /* не критично */ }
}

const state = {
  status: null,
  strategies: [],
  selected: readStoredSelected(),
  testMode: "standard",
  selectedTests: new Set(),
  job: null,
  reports: [],
  versionCheck: null,
  pollTimer: null,
  settings: null,
  settingsReady: false,
  langApplied: false, // язык из настроек применён; дальше его меняет список
  autoUpdateAttempted: false,
};

const TAB_ORDER = ["home", "strategies", "tests", "sites", "updates", "diagnostics"];

// Поля, которые пользователь поменял, но ещё не применил: опрос статуса
// (раз в 3 секунды) их не перезаписывает.
const editedFields = new Set();

/* ---------- язык интерфейса ---------- */

// Исходные тексты — русские. Английский берётся из словаря I18N_EN (пакет
// internal/i18n): точное совпадение текста узла или шаблон с {0}, {1}…
// При английском языке новые и изменённые узлы переводятся сами.
let uiLang = "ru";
let i18nTemplates = []; // {re, replace} — по одному на шаблон словаря
// Исходник каждого узла хранится отдельно: у разных русских строк перевод
// может совпасть (Запустить и Выполнить → Run), общего обратного словаря мало.
const i18nSourceText = new WeakMap(); // текстовый узел → исходный текст
const i18nSourceHTML = new Map(); // элемент data-i18n → исходная разметка
const i18nSourcePlaceholder = new Map(); // поле → исходный placeholder
let i18nTitle = ""; // исходный <title>
let i18nBusy = false;
let i18nObserver = null;

function i18nTable() {
  return (window.I18N_EN && I18N_EN.text) || {};
}

function i18nCompile() {
  i18nTemplates = [];
  for (const [ru, en] of Object.entries(i18nTable())) {
    if (!/\{\d+\}/.test(ru)) continue;
    const parts = ru.split(/\{\d+\}/);
    let re = "";
    for (let i = 0; i + 1 < parts.length; i++) {
      const group = i + 2 < parts.length ? "(.*?)" : "(.*)";
      re += i18nEscape(parts[i]) + group;
    }
    re += i18nEscape(parts[parts.length - 1]);
    i18nTemplates.push({
      re: new RegExp("^" + re + "$"),
      replace: en.replace(/\{(\d+)\}/g, (_, n) => "$" + (Number(n) + 1)),
    });
  }
  // Более длинные шаблоны проверяются первыми.
  i18nTemplates.sort((a, b) => b.re.source.length - a.re.source.length);
}

function i18nEscape(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

// t переводит строку (при русском языке возвращает её же). Подстановки
// внутри шаблона переводятся тем же словарем.
function t(text) {
  const table = i18nTable();
  if (uiLang !== "en") return text;
  if (table[text]) return table[text];
  for (const p of i18nTemplates) {
    const m = p.re.exec(text);
    if (!m) continue;
    const groups = m.slice(1).map(t);
    return p.replace.replace(/\$(\d+)/g, (_, n) => groups[Number(n) - 1]);
  }
  // Строки, склеенные через « · », переводятся по частям.
  if (text.includes(" · ")) {
    const parts = text.split(" · ");
    const out = parts.map(t);
    if (out.some((part, i) => part !== parts[i])) return out.join(" · ");
  }
  return text;
}

function translateTextNode(node) {
  if (i18nBusy || node.nodeType !== 3 || !node.parentElement) return;
  if (node.parentElement.closest("[data-no-i18n]")) return;
  const raw = node.nodeValue;
  const lead = raw.match(/^\s*/)[0];
  const trail = raw.match(/\s*$/)[0];
  const core = raw.slice(lead.length, raw.length - trail.length);
  let out;
  if (uiLang === "en") {
    if (!core) return;
    i18nSourceText.set(node, raw);
    // Многострочный текст (журнал задачи) переводится построчно.
    const text = core.includes("\n")
      ? core.split("\n").map((line) => { const pad = line.match(/^\s*/)[0]; return pad + t(line.trim()); }).join("\n")
      : t(core);
    out = lead + text + trail;
  } else {
    if (!i18nSourceText.has(node)) return;
    out = i18nSourceText.get(node);
    i18nSourceText.delete(node);
  }
  if (out === raw) return;
  i18nBusy = true;
  node.nodeValue = out;
  i18nBusy = false;
}

// Элементы с разметкой (data-i18n) заменяются целиком; при русском языке
// возвращается исходная разметка.
function translateElement(el) {
  const html = window.I18N_EN && I18N_EN.html && I18N_EN.html[el.dataset.i18n];
  if (uiLang === "en" && html) {
    if (!i18nSourceHTML.has(el)) i18nSourceHTML.set(el, el.innerHTML);
    if (el.innerHTML !== html) el.innerHTML = html;
  } else if (i18nSourceHTML.has(el) && el.innerHTML !== i18nSourceHTML.get(el)) {
    el.innerHTML = i18nSourceHTML.get(el);
  }
}

function translateTree(root) {
  if (!root || root.nodeType !== 1 || !root.querySelectorAll) return;
  root.querySelectorAll("[data-i18n]").forEach(translateElement);
  root.querySelectorAll("[placeholder]").forEach((el) => {
    if (!i18nSourcePlaceholder.has(el)) i18nSourcePlaceholder.set(el, el.placeholder);
    const out = t(i18nSourcePlaceholder.get(el));
    if (out !== el.placeholder) el.placeholder = out;
  });
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) translateTextNode(n);
}

function i18nWatch() {
  if (i18nObserver) i18nObserver.disconnect();
  i18nObserver = new MutationObserver((mutations) => {
    for (const m of mutations) {
      if (i18nBusy) return;
      if (m.type === "characterData") {
        translateTextNode(m.target);
      } else {
        m.addedNodes.forEach((n) => (n.nodeType === 3 ? translateTextNode(n) : translateTree(n)));
      }
    }
  });
  i18nObserver.observe(document.body, { childList: true, subtree: true, characterData: true });
}

// setLanguage переключает язык окна: переводит уже показанное и дальше
// следит за новыми узлами (только при английском — русский это исходник).
function setLanguage(lang) {
  lang = lang === "en" ? "en" : "ru";
  $("langSelect").value = lang;
  if (lang === uiLang) return;
  uiLang = lang;
  document.documentElement.lang = uiLang;
  if (uiLang === "en") {
    i18nTitle = document.title;
    document.title = t(i18nTitle);
  } else if (i18nTitle) {
    document.title = i18nTitle;
  }
  if (i18nObserver) {
    i18nObserver.disconnect();
    i18nObserver = null;
  }
  translateTree(document.body);
  if (uiLang === "en") i18nWatch();
  // Динамические строки с подстановками переведёт повторная отрисовка.
  if (state.status) applyStatus(state.status);
  if (state.job) updateJob(state.job);
  if (state.strategies.length) {
    renderStrategyList();
    renderTestStrategies();
  }
}

let settingsTimer = null;
function currentUISettings() {
  const base = state.settings || {};
  return {
    strategy: state.selected || base.strategy || "general",
    autoInstallUpdates: $("autoInstallUpdates").checked,
    theme: document.body.classList.contains("light") ? "light" : "dark",
    lang: uiLang,
    testInit: parseFloat($("testInit").value) || 5,
    testTimeout: parseFloat($("testTimeout").value) || 5,
    testWorkers: parseInt($("testWorkers").value, 10) || 8,
    siteTimeout: parseFloat($("siteTimeout").value) || 10,
    siteAdd: $("siteAdd").checked,
    startHidden: $("startHidden").checked,
    // Плашку «прогоните тесты» ставит zapretctl после обновления; страница
    // лишь передаёт её решение — тесты пройдены или пользователь скрыл.
    testsRecommended: !!base.testsRecommended,
  };
}

function persistSettings() {
  if (!state.settingsReady) return;
  const s = currentUISettings();
  state.settings = s;
  if (settingsTimer) clearTimeout(settingsTimer);
  settingsTimer = setTimeout(async () => {
    try {
      const saved = await api("set-settings", { settings: s });
      state.settings = saved;
    } catch (e) { /* не критично для работы */ }
  }, 250);
}

function applySettings(s) {
  if (!s) return;
  state.settings = s;
  state.settingsReady = true;
  // Язык берётся из настроек один раз: опрос статуса идёт каждые 3 секунды
  // и ответом со старым языком отменил бы только что выбранный.
  if (!state.langApplied) {
    state.langApplied = true;
    setLanguage(s.lang || "ru");
  }
  document.body.classList.toggle("light", s.theme === "light");
  $("btnTheme").textContent = s.theme === "light" ? "Тёмная тема" : "Светлая тема";
  $("autoInstallUpdates").checked = !!s.autoInstallUpdates;
  $("testInit").value = s.testInit;
  $("testTimeout").value = s.testTimeout;
  $("testWorkers").value = s.testWorkers;
  $("siteTimeout").value = s.siteTimeout;
  $("siteAdd").checked = !!s.siteAdd;
  $("startHidden").checked = !!s.startHidden;
  $("testsBanner").classList.toggle("hidden", !s.testsRecommended);
  if (s.strategy && state.strategies.some((x) => x.name === s.strategy) && s.strategy !== state.selected) {
    state.selected = s.strategy;
    $("mainStrategy").value = s.strategy;
    renderStrategyList();
    loadPreview(s.strategy);
  }
}

const PAGE_TITLES = {
  home: "Главная",
  strategies: "Стратегии",
  tests: "Тесты",
  sites: "Сайты",
  updates: "Обновления и hosts",
  diagnostics: "Диагностика",
};

const SVC_STATES = {
  RUNNING: "Работает",
  STOPPED: "Остановлена",
  START_PENDING: "Запускается…",
  STOP_PENDING: "Останавливается…",
  PAUSED: "На паузе",
  PAUSE_PENDING: "Приостанавливается…",
  CONTINUE_PENDING: "Продолжается…",
};

function esc(value) {
  return String(value ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
}
function escAttr(value) {
  return esc(value).replace(/'/g, "&#39;");
}

async function api(method, payload = {}) {
  if (!window.zret) throw new Error("Нет связи с zapretctl (мост WebView2 недоступен)");
  const raw = await window.zret(method, JSON.stringify(payload || {}));
  let resp;
  try {
    resp = JSON.parse(raw);
  } catch (e) {
    throw new Error("Некорректный ответ zapretctl: " + raw);
  }
  if (!resp.ok) {
    const err = new Error(resp.error || "Неизвестная ошибка");
    err.code = resp.code || "";
    throw err;
  }
  return resp.data;
}

function toast(text, type = "") {
  const box = $("toasts");
  const el = document.createElement("div");
  el.className = "toast " + type;
  el.textContent = text;
  box.appendChild(el);
  setTimeout(() => el.remove(), 4500);
}

function handleError(err) {
  const message = (err && err.message) || String(err);
  if (err && err.code === "need_admin") {
    showAdminModal(message);
    return;
  }
  toast(message, "fail");
}

/* ---------- modal ---------- */

let modalHandler = null;

function openModal({ title, text = "", pre = "", okText = "OK", cancelText = null, onOk = null }) {
  $("modalTitle").textContent = title || "";
  $("modalText").textContent = text || "";
  const preEl = $("modalPre");
  if (pre) {
    preEl.textContent = pre;
    preEl.classList.remove("hidden");
  } else {
    preEl.classList.add("hidden");
  }
  $("modalOk").textContent = okText;
  const cancel = $("modalCancel");
  if (cancelText) {
    cancel.textContent = cancelText;
    cancel.classList.remove("hidden");
  } else {
    cancel.classList.add("hidden");
  }
  modalHandler = onOk || null;
  $("modal").classList.remove("hidden");
}

function closeModal() {
  $("modal").classList.add("hidden");
  modalHandler = null;
}

function showAdminModal(message) {
  openModal({
    title: "Нужны права администратора",
    text: (message ? message + "\n\n" : "") +
      "Действие можно выполнить только с повышенными правами.\nПерезапустить zapretctl от имени администратора? Текущее окно закроется и откроется новое с правами администратора.",
    okText: "Перезапустить",
    cancelText: "Отмена",
    onOk: async () => {
      try {
        await api("elevate");
        toast("Запускаю от имени администратора…", "ok");
      } catch (e) {
        handleError(e);
      }
    },
  });
}

/* ---------- status ---------- */

function setCard(id, value, sub, dotClass) {
  const dotIds = { svcZapret: "dotZapret", svcDivert: "dotDivert", winwsState: "dotWinws", elevatedState: "dotElevated" };
  $(id).textContent = value;
  $(id + "Sub").textContent = sub;
  $(dotIds[id]).className = "dot " + (dotClass || "");
}

function applyStatus(st) {
  state.status = st;
  $("versionLine").textContent = "zapretctl " + (st.appVersion || "?") + " · zapret " + (st.version || "?");

  const badge = $("elevatedBadge");
  if (st.elevated) {
    badge.textContent = "администратор";
    badge.className = "badge ok";
    $("btnElevate").classList.add("hidden");
  } else {
    badge.textContent = "без прав администратора";
    badge.className = "badge warn";
    $("btnElevate").classList.remove("hidden");
  }
  // Автозапуск живёт в реестре, а не в настройках: состояние берётся из статуса.
  $("autoStart").checked = !!st.autostart;

  // Первый запуск: дистрибутива нет, показываем только установку.
  document.body.classList.toggle("setup-mode", !!st.setup);
  if (st.setup) {
    applySetup(st);
    return;
  }

  const z = st.services.zapret;
  if (z.error) {
    $("svcZapret").textContent = "Ошибка";
    $("svcZapretSub").textContent = z.error;
    $("dotZapret").className = "dot fail";
  } else if (!z.installed) {
    setCard("svcZapret", "Не установлена", "служба Windows «zapret»", "");
  } else {
    const running = z.state === "RUNNING";
    setCard("svcZapret", SVC_STATES[z.state] || z.state, "состояние: " + z.state, running ? "ok" : (z.state.includes("PENDING") ? "warn" : ""));
  }

  const d = st.services.windivert;
  if (d.error) {
    $("svcDivert").textContent = "Ошибка";
    $("svcDivertSub").textContent = d.error;
    $("dotDivert").className = "dot fail";
  } else if (!d.installed) {
    setCard("svcDivert", "Не установлен", "драйвер перехвата пакетов", "");
  } else {
    const active = d.state === "RUNNING";
    setCard("svcDivert", SVC_STATES[d.state] || d.state, "служба WinDivert", active ? "ok" : (d.state.includes("PENDING") ? "warn" : ""));
  }

  setCard("winwsState", st.winwsRunning ? "Запущен" : "Не запущен", "процесс обхода winws.exe", st.winwsRunning ? "ok" : "");
  setCard("elevatedState", st.elevated ? "Администратор" : "Пользователь", "права Windows", st.elevated ? "ok" : "warn");

  const g = st.filters.game;
  const full = "1024-65535";
  let gfMode = "off";
  if (g.tcp === full && g.udp === full) gfMode = "all";
  else if (g.tcp === full) gfMode = "tcp";
  else if (g.udp === full) gfMode = "udp";
  document.querySelectorAll("#gfButtons button").forEach((b) => b.classList.toggle("active", b.dataset.gf === gfMode));
  $("gfStatus").textContent = g.status || gfMode;
  for (const [id, value] of [["gfTcp", g.rangeTCP], ["gfUdp", g.rangeUDP]]) {
    if (!editedFields.has(id)) $(id).value = value || "";
  }
  renderYouTubeWS(st.filters.youtubeWS);
  $("ipsetStatus").textContent = st.filters.ipset;
  $("autoStatus").textContent = st.filters.autoUpdate ? "enabled" : "disabled";
  const updIpset = $("updIpset");
  if (updIpset) updIpset.textContent = st.filters.ipset;
  if (st.hostsPath && $("hostsPathText")) $("hostsPathText").textContent = st.hostsPath;
  $("updatedAt").textContent = "обновлено " + st.updatedAt;
  const svcCmd = $("serviceCmd");
  const bp = (z.binaryPath || "").trim();
  if (svcCmd) {
    svcCmd.textContent = z.installed && bp ? "Команда службы: " + bp : "";
    svcCmd.classList.toggle("hidden", !(z.installed && bp));
  }
  // Стратегия службы и кнопки под её состояние: установленную службу можно
  // переустановить с другой стратегией или запустить, если она остановлена.
  $("serviceStrategy").textContent = z.installed && z.strategy ? "Стратегия службы: " + z.strategy : "";
  $("btnInstall").textContent = z.installed ? "Переустановить службу с выбранной стратегией" : "Установить службу с выбранной стратегией";
  $("btnStartService").classList.toggle("hidden", !(z.installed && z.state === "STOPPED"));
  // Приветственная карточка — пока ни служба, ни движок не настроены.
  $("welcomeCard").classList.toggle("hidden", z.installed || !!st.winwsRunning);
  const au = st.appUpdate;
  $("appUpdateText").textContent = !au ? "проверка…"
    : au.error ? "не удалось проверить: " + au.error
    : au.available ? "установлена " + au.local + " · доступна " + au.latest
    : "установлена последняя версия (" + au.local + ")";
  $("btnSelfRollback").classList.toggle("hidden", !(au && au.canRollback));
  if ($("verCurrent")) $("verCurrent").textContent = st.version || "—";

  const runHint = $("runHint");
  if (!st.elevated) {
    runHint.textContent = "Для запуска, остановки, установки службы и тестов нужны права администратора. Нажмите «Запустить от администратора» слева.";
  } else if (serviceRunning()) {
    runHint.textContent = "Работает служба zapret. «Запустить» остановит её и поднимет движок вручную — обратно службу вернёт кнопка «Запустить службу».";
  } else if (st.winwsRunning) {
    runHint.textContent = "winws.exe уже запущен. Чтобы сменить стратегию, сначала нажмите «Остановить».";
  } else if (z.installed) {
    runHint.textContent = "Служба zapret установлена, но остановлена: «Запустить службу» включает её, «Запустить» — ручной запуск движка.";
  } else {
    runHint.textContent = "Запуск поднимает winws.exe с выбранной стратегией. Установленная служба использует ту же стратегию, что выбрана в списке.";
  }

  if (st.versionCheck) applyVersionCheck(st.versionCheck);
  if (st.lastDiag && st.lastDiag.length && !state.diagRendered) {
    state.diagRendered = true;
    renderDiagnostics(st.lastDiag);
  }
}

function inSetup() {
  return !!(state.status && state.status.setup);
}

async function refreshStatus(showErrors = false) {
  try {
    const st = await api("status");
    applyStatus(st);
  } catch (e) {
    if (showErrors) handleError(e);
  }
}

/* Первый запуск: предложенная папка и судьба файлов программы. Введённый
   пользователем путь не перезаписываем. */
function applySetup(st) {
  const info = st.setupInfo || {};
  if (!$("setupRoot").value) $("setupRoot").value = info.root || "";
  $("setupNote").textContent = info.movingExes
    ? "Файлы программы будут перенесены в " + info.home + " (ярлык — в меню «Пуск»)."
    : "Файлы программы остаются в " + info.home + ".";
  $("pageTitle").textContent = "Первый запуск";
  $("updatedAt").textContent = "обновлено " + st.updatedAt;
  if (!state.langApplied) {
    state.langApplied = true;
    setLanguage(st.lang || "ru");
  }
}

/* Служба zapret установлена и не остановлена: ручной запуск и тесты
   требуют подтверждения, потому что остановят её. */
function serviceRunning() {
  const z = state.status && state.status.services.zapret;
  return !!(z && z.installed && !z.error && z.state !== "STOPPED");
}

/* ---------- YouTube WS ---------- */

const YT_WS_MODES = [
  ["disabled", "disabled — выключено"],
  ["ws-fake", "ws-fake — fake + multidisorder"],
  ["ws-disorder", "ws-disorder — multidisorder (по умолчанию)"],
  ["ws-disorder2", "ws-disorder2 — multidisorder, другие позиции"],
];

// mode пуст в сборке 1.x — там панели нет.
function renderYouTubeWS(mode) {
  $("ytwsPanel").classList.toggle("hidden", !mode);
  if (!mode) return;
  const modes = YT_WS_MODES.some(([m]) => m === mode) ? YT_WS_MODES : [[mode, mode], ...YT_WS_MODES];
  const sel = $("ytwsMode");
  // Список пересобирается, только когда он меняется, — иначе слетал бы выбор.
  const key = modes.map(([m]) => m).join(",");
  if (sel.dataset.modes !== key) {
    sel.innerHTML = modes.map(([m, label]) => `<option value="${escAttr(m)}">${esc(label)}</option>`).join("");
    sel.dataset.modes = key;
  }
  if (!editedFields.has("ytwsMode")) sel.value = mode;
}

/* ---------- strategies ---------- */

async function loadStrategies() {
  state.strategies = await api("strategies");
  const names = state.strategies.map((s) => s.name);
  if (!state.selected || !names.includes(state.selected)) {
    state.selected = names.includes("general") ? "general" : (names[0] || "");
  }
  if (state.selectedTests.size === 0) {
    for (const n of names) state.selectedTests.add(n);
  }
  renderMainStrategyOptions();
  renderStrategyList();
  renderTestStrategies();
  if (state.selected) await loadPreview(state.selected);
}

function renderMainStrategyOptions() {
  const sel = $("mainStrategy");
  sel.innerHTML = "";
  for (const s of state.strategies) {
    const o = document.createElement("option");
    o.value = s.name;
    o.textContent = s.name + (s.summary ? " — " + s.summary : "");
    sel.appendChild(o);
  }
  if (state.selected) sel.value = state.selected;
}

function renderStrategyList() {
  const query = ($("strategySearch").value || "").trim().toLowerCase();
  const list = state.strategies.filter((s) =>
    !query || s.name.toLowerCase().includes(query) || (s.summary || "").toLowerCase().includes(query)
  );
  const el = $("strategyList");
  if (!list.length) {
    el.innerHTML = '<span class="muted small">Ничего не найдено.</span>';
    return;
  }
  el.innerHTML = list.map((s) => `
    <div class="strategy-item ${s.name === state.selected ? "selected" : ""}" data-name="${escAttr(s.name)}">
      <span class="radio"></span>
      <div class="strategy-args">
        <div class="strategy-name">${esc(s.name)}</div>
        <div class="strategy-summary">${esc(s.summary || "")}${s.summary ? " · " : ""}${s.argCount} аргументов · ${esc(s.source || "")}</div>
      </div>
    </div>`).join("");
  el.querySelectorAll(".strategy-item").forEach((item) => {
    item.addEventListener("click", () => selectStrategy(item.dataset.name));
  });
  // Надпись приветственной карточки зависит от выбранной стратегии.
  $("btnWelcomeInstall").textContent = "Установить службу" + (state.selected ? " (" + state.selected + ")" : "");
}

async function loadPreview(name) {
  const nameEl = $("argsName");
  const pre = $("argsPreview");
  nameEl.textContent = "Загрузка аргументов…";
  try {
    const d = await api("dump", { name });
    if (state.selected !== name) return;
    nameEl.textContent = d.name + " · " + d.exe;
    pre.textContent = d.args.map((a, i) => String(i + 1).padStart(3, " ") + "  " + a).join("\n");
  } catch (e) {
    nameEl.textContent = "Не удалось получить аргументы";
    pre.textContent = e.message || String(e);
  }
}

function selectStrategy(name) {
  if (!state.strategies.some((s) => s.name === name)) return;
  state.selected = name;
  storeSelected(name);
  persistSettings();
  $("mainStrategy").value = name;
  renderStrategyList();
  loadPreview(name);
}

/* ---------- active fakes ---------- */

function renderFakes(info) {
  const active = info.active || {};
  const none = "не совпадает ни с одной заготовкой";
  $("fakeDiscord").textContent = active.discord || none;
  $("fakeGame").textContent = active.game || none;
  const el = $("fakeList");
  if (!info.files || !info.files.length) {
    el.innerHTML = '<span class="muted small">В bin\\ нет заготовок *.bin.</span>';
    return;
  }
  el.innerHTML = info.files.map((f) => {
    const tags = ["discord", "game"].filter((k) => active[k] === f.name)
      .map((k) => `<span class="pill ok">${k === "discord" ? "Discord" : "Game"}</span>`).join(" ");
    return `<div class="fake-row ${tags ? "active" : ""}">
      <span class="mono small fake-name" title="${escAttr(f.name)}">${esc(f.name)}</span>
      ${tags}
      <span class="muted small">${f.size} байт</span>
      <button class="btn small" data-fake-kind="discord" data-fake-name="${escAttr(f.name)}">Для Discord</button>
      <button class="btn small" data-fake-kind="game" data-fake-name="${escAttr(f.name)}">Для Game</button>
    </div>`;
  }).join("");
}

async function refreshFakes() {
  try {
    renderFakes(await api("fakes"));
  } catch (e) {
    $("fakeList").innerHTML = '<span class="muted small">Не удалось получить список заготовок.</span>';
  }
}

/* ---------- tests ---------- */

function renderTestStrategies() {
  const all = $("testAll").checked;
  const el = $("testStrategyList");
  el.innerHTML = state.strategies.map((s) => `
    <label><input type="checkbox" value="${escAttr(s.name)}" ${all || state.selectedTests.has(s.name) ? "checked" : ""} ${all ? "disabled" : ""}> ${esc(s.name)}</label>`).join("");
  el.classList.toggle("disabled", all);
}

function testPayload() {
  const all = $("testAll").checked;
  const names = all ? [] : [...state.selectedTests];
  if (!all && names.length === 0) {
    toast("Выберите хотя бы одну стратегию", "warn");
    return null;
  }
  const num = (id, def) => {
    const v = parseFloat($(id).value);
    return isFinite(v) && v > 0 ? v : def;
  };
  return {
    type: "test",
    mode: state.testMode,
    all,
    names,
    init: num("testInit", 5),
    timeout: num("testTimeout", 5),
    workers: Math.max(1, Math.round(num("testWorkers", 8))),
    host: state.testMode === "dpi" ? $("testHost").value.trim() : "",
  };
}

function renderTestResult(outcome) {
  const host = $("testResult");
  if (!outcome || !Array.isArray(outcome.summaries)) {
    host.innerHTML = "";
    return;
  }
  const dpi = outcome.mode === "dpi";
  let html = '<table class="results"><thead><tr><th>Стратегия</th><th class="num-cell">OK</th><th class="num-cell">FAIL</th>' +
    (dpi ? '<th class="num-cell">UNSUP</th><th class="num-cell">BLOCKED</th>' : "") + "</tr></thead><tbody>";
  for (const s of outcome.summaries) {
    html += `<tr class="${s.name === outcome.best ? "best" : ""}"><td>${esc(s.name)}${s.name === outcome.best ? " ★" : ""}</td>` +
      `<td class="num-cell">${s.ok}</td><td class="num-cell">${s.fail}</td>` +
      (dpi ? `<td class="num-cell">${s.unsup}</td><td class="num-cell">${s.blocked}</td>` : "") + "</tr>";
  }
  html += "</tbody></table>";
  if (outcome.best) {
    html += `<div class="row" style="margin-top:12px"><span class="muted">Лучшая стратегия: <b style="color:var(--accent)">${esc(outcome.best)}</b></span>` +
      `<button class="btn small primary" id="btnUseBest">Применить лучшую</button></div>`;
  }
  host.innerHTML = html;
  const bestBtn = $("btnUseBest");
  if (bestBtn) {
    bestBtn.addEventListener("click", () => {
      selectStrategy(outcome.best);
      startAction({ type: "run", name: outcome.best });
    });
  }
}

/* ---------- reports ---------- */

async function refreshReports() {
  try {
    state.reports = await api("reports");
    const el = $("reportsList");
    if (!state.reports.length) {
      el.innerHTML = '<span class="muted small">Отчётов пока нет.</span>';
      return;
    }
    el.innerHTML = state.reports.map((r) => `
      <div class="report-row">
        <span class="mono small">${esc(r.name)}</span>
        <span class="muted small">${esc(r.modTime)} · ${Math.max(1, Math.round(r.size / 1024))} КБ
          <button class="btn small ghost" data-report="${escAttr(r.name)}">Открыть</button>
        </span>
      </div>`).join("");
  } catch (e) {
    $("reportsList").innerHTML = '<span class="muted small">Не удалось получить список отчётов.</span>';
  }
}

/* ---------- updates / hosts ---------- */

function applyVersionCheck(info) {
  if (!info) return;
  state.versionCheck = info;
  $("verCurrent").textContent = info.local || "—";
  $("verLatest").textContent = info.available ? info.remote + " — доступно обновление" : info.remote + " — актуально";
  const links = $("updateLinks");
  links.innerHTML = "";
  if (info.available) {
    const b1 = document.createElement("button");
    b1.className = "btn small";
    b1.textContent = "Открыть страницу релиза";
    b1.addEventListener("click", () => api("open-url", { url: info.releasePage }).catch(handleError));
    links.appendChild(b1);
    const b2 = document.createElement("button");
    b2.className = "btn small ghost";
    b2.textContent = "Страница загрузки";
    b2.addEventListener("click", () => api("open-url", { url: info.downloadPage }).catch(handleError));
    links.appendChild(b2);
  }
  $("btnDownloadUpdate").classList.toggle("hidden", !info.available);
  const autoBtn = $("btnAutoUpdate");
  if (autoBtn) autoBtn.classList.toggle("hidden", !info.available);
}

function renderHostsResult(res) {
  if (!res) return;
  state.hostsResult = res;
  $("hostsPathText").textContent = res.hostsPath || "—";
  const el = $("hostsStatusText");
  if (res.applied) {
    el.textContent = "Блок hosts обновлён. Резервная копия: " + (res.backup || "—");
    el.className = "small";
    el.style.color = "var(--ok)";
  } else if (res.needsUpdate) {
    el.textContent = "hosts требует обновления. Скачанный блок: " + (res.candidate || "utils\\hosts.update.txt");
    el.className = "small";
    el.style.color = "var(--warn)";
  } else {
    el.textContent = "hosts актуален: нужные записи уже присутствуют.";
    el.className = "small";
    el.style.color = "var(--ok)";
  }
  $("btnApplyHosts").classList.toggle("hidden", !(res.needsUpdate && !res.applied));
}

/* ---------- diagnostics ---------- */

function renderDiagnostics(checks) {
  const icons = { ok: "✓", warn: "!", fail: "✕" };
  const el = $("diagList");
  if (!checks || !checks.length) {
    el.innerHTML = '<span class="muted small">Нет данных. Нажмите «Проверить».</span>';
    return;
  }
  el.innerHTML = checks.map((c) => `
    <div class="diag-item">
      <div class="diag-icon ${esc(c.status)}">${icons[c.status] || "?"}</div>
      <div>
        <div class="diag-title">${esc(c.title)}</div>
        <div class="diag-detail">${esc(c.detail || "")}${c.link ? ` <a href="#" data-link="${escAttr(c.link)}">подробнее</a>` : ""}${c.action ? ` <button class="btn small" data-diag-action="${escAttr(c.action)}">${esc((DIAG_FIX[c.action] || {}).label || c.action)}</button>` : ""}</div>
      </div>
    </div>`).join("");
  el.querySelectorAll("a[data-link]").forEach((a) => {
    a.addEventListener("click", (ev) => {
      ev.preventDefault();
      api("open-url", { url: a.dataset.link }).catch(handleError);
    });
  });
  el.querySelectorAll("button[data-diag-action]").forEach((b) => {
    b.addEventListener("click", () => confirmDiagFix(b.dataset.diagAction));
  });
}

async function runDiagnose() {
  const btn = $("btnDiagnose");
  btn.disabled = true;
  btn.textContent = "Проверяю…";
  try {
    const checks = await api("diagnose");
    renderDiagnostics(checks);
  } catch (e) {
    handleError(e);
  } finally {
    btn.disabled = false;
    btn.textContent = "Проверить";
  }
}

/* ---------- sites / autolist ---------- */

function renderSiteResults(reports) {
  const host = $("siteResults");
  if (!Array.isArray(reports)) {
    host.innerHTML = "";
    return;
  }
  if (!reports.length) {
    host.innerHTML = '<p class="muted small">Нет результатов.</p>';
    return;
  }
  let html = '<table class="results"><thead><tr><th>Адрес / домен</th><th>Статус</th><th>Что сделано</th></tr></thead><tbody>';
  for (const r of reports) {
    let cls = "fail";
    let label = "не загружается";
    if (r.reachable) {
      cls = "ok";
      label = "загружается";
    } else if (r.excluded) {
      cls = "warn";
      label = "исключён";
    } else if (r.addedHost || (r.addedIPs && r.addedIPs.length)) {
      cls = "work";
      label = "добавлен";
    }
    const shown = r.host || r.input || "";
    const original = r.input && r.host && r.input !== r.host ? `<div class="muted small">${esc(r.input)}</div>` : "";
    const ips = r.addedIPs && r.addedIPs.length ? `<div class="muted small mono">+ ${esc(r.addedIPs.join(", "))}</div>` : "";
    html += `<tr>
      <td><span class="mono small">${esc(shown)}</span>${original}</td>
      <td><span class="pill ${cls}">${label}</span><div class="muted small">${esc(r.probe || "")}</div></td>
      <td>${esc(r.message || "")}${r.error ? `<div class="muted small" style="color:var(--fail)">${esc(r.error)}</div>` : ""}${ips}</td>
    </tr>`;
  }
  html += "</tbody></table>";
  host.innerHTML = html;
}

function renderFixSiteResult(res) {
  const host = $("siteFixResult");
  if (!res || !res.report) {
    host.innerHTML = "";
    return;
  }
  const r = res.report;
  let icon = "warn";
  let title = "Списки изменены, но сайт всё ещё недоступен";
  if (r.reachable) {
    icon = "ok";
    title = "Сайт уже загружается — изменения не нужны";
  } else if (res.afterReachable) {
    icon = "ok";
    title = "Доступ восстановлен";
  } else if (!res.restarted) {
    icon = "warn";
    title = "Списки изменены — запустите zapret и проверьте сайт снова";
  } else {
    icon = "fail";
    title = "Сайт всё ещё не загружается";
  }
  const details = [];
  if (r.message) details.push(r.message);
  if (r.probe) details.push("До: " + r.probe);
  if (res.restarted) details.push("zapret перезапущен");
  if (res.afterProbe) details.push("После: " + res.afterProbe);
  if (!res.afterReachable && res.restarted) details.push("Попробуйте вкладку «Тесты» и выберите другую стратегию.");
  const mark = icon === "ok" ? "✓" : icon === "fail" ? "✕" : "!";
  host.innerHTML = `<div class="diag-item" style="margin-top:12px">
    <div class="diag-icon ${icon}">${mark}</div>
    <div><div class="diag-title">${esc(r.host || r.input || "")}: ${esc(title)}</div>
    <div class="diag-detail">${details.map(esc).join(" · ")}</div></div></div>`;
}

async function refreshAutoHistory() {
  const el = $("autoHistoryList");
  if (!el) return;
  try {
    const recs = await api("auto-history");
    if (!recs || !recs.length) {
      el.innerHTML = '<span class="muted small">Автодобавлений пока нет.</span>';
      return;
    }
    el.innerHTML = recs.slice().reverse().map((rec) => {
      const hosts = rec.hosts && rec.hosts.length ? " · домены: " + rec.hosts.join(", ") : "";
      const ips = rec.ips && rec.ips.length ? " · IP: " + rec.ips.slice(0, 4).join(", ") + (rec.ips.length > 4 ? " …" : "") : "";
      return `<div class="report-row">
        <span class="mono small">${esc(rec.host)}</span>
        <span class="muted small">${esc(rec.addedAt || "")}${esc(hosts)}${esc(ips)}
          <button class="btn small danger-outline" data-auto-host="${escAttr(rec.host)}">Удалить</button>
        </span></div>`;
    }).join("");
  } catch (e) {
    el.innerHTML = '<span class="muted small">Журнал недоступен</span>';
  }
}

async function showWinwsLog() {
  try {
    const r = await api("log-tail");
    if (!r.content) {
      toast("Лог winws пуст — запустите winws.exe", "warn");
      return;
    }
    openModal({ title: "Лог winws: " + r.path, pre: r.content, okText: "Закрыть" });
  } catch (e) {
    handleError(e);
  }
}

/* Исправления диагностики: надпись кнопки в строке проверки и текст
   подтверждения. В CLI те же действия — команды clear-discord-cache,
   remove-windivert, remove-conflicts, enable-timestamps. */
const DIAG_FIX = {
  "delete-windivert": {
    label: "Удалить WinDivert",
    title: "Удалить службу WinDivert?",
    text: "Служба WinDivert будет остановлена и удалена. Делайте это только если winws.exe не запущен и драйвер не использует другая программа. Продолжить?",
  },
  "remove-conflicts": {
    label: "Удалить конфликтующие службы",
    title: "Удалить конфликтующие службы?",
    text: "Будут остановлены и удалены службы GoodbyeDPI / discordfix_zapret / winws1 / winws2, если они установлены. Продолжить?",
  },
  "enable-timestamps": {
    label: "Включить TCP timestamps",
    title: "Включить TCP timestamps?",
    text: "Будет выполнена команда netsh interface tcp set global timestamps=enabled. Продолжить?",
  },
  "clear-discord-cache": {
    label: "Очистить кэш Discord",
    title: "Очистить кэш Discord?",
    text: "Запущенный Discord будет закрыт. У всех каналов Discord (Stable, PTB, Canary, Development) будут удалены Cache, Code Cache и GPUCache. Продолжить?",
  },
};

function confirmDiagFix(kind) {
  const fix = DIAG_FIX[kind];
  if (!fix) return;
  openModal({
    title: fix.title,
    text: fix.text,
    okText: "Выполнить",
    cancelText: "Отмена",
    onOk: () => { startAction({ type: "diag-fix", value: kind }); },
  });
}

function maybeAutoUpdate() {
  if (!state.settingsReady || !state.settings || !state.settings.autoInstallUpdates) return;
  if (state.autoUpdateAttempted) return;
  if (state.job && state.job.state === "running") return;
  state.autoUpdateAttempted = true;
  startAction({ type: "auto-update" });
}

/* ---------- jobs ---------- */

function updateJob(job) {
  state.job = job;
  const panel = $("jobPanel");
  if (!job) {
    panel.classList.add("hidden");
    return;
  }
  panel.classList.remove("hidden");
  $("jobTitle").textContent = job.title || "Задача";
  const badge = $("jobState");
  const labels = { running: "выполняется", done: "готово", error: "ошибка", cancelled: "отменено" };
  const classes = { running: "work", done: "ok", error: "fail", cancelled: "warn" };
  badge.textContent = labels[job.state] || job.state;
  badge.className = "pill " + (classes[job.state] || "");
  $("btnJobCancel").classList.toggle("hidden", job.state !== "running");
  $("btnJobDismiss").classList.toggle("hidden", job.state === "running");
  $("jobMessage").textContent = job.message || (job.error ? ("Ошибка: " + job.error) : "");
  const bar = $("jobBar");
  let pct = 0;
  if (job.total > 0) pct = Math.max(0, Math.min(100, Math.round((job.done / job.total) * 100)));
  else if (job.state === "running") pct = 15;
  else if (job.state === "done") pct = 100;
  bar.style.width = pct + "%";
  const logsEl = $("jobLogs");
  const atBottom = logsEl.scrollTop + logsEl.clientHeight >= logsEl.scrollHeight - 30;
  logsEl.textContent = (job.logs || []).join("\n");
  if (atBottom) logsEl.scrollTop = logsEl.scrollHeight;

  if (job.state !== "running") {
    if (job.kind === "test") renderTestResult(job.result);
    if (job.kind === "site-check" && job.state === "done") renderSiteResults(job.result);
    if (job.kind === "fix-site" && job.state === "done") renderFixSiteResult(job.result);
    if ((job.kind === "site-check" || job.kind === "fix-site") && job.state === "done") refreshAutoHistory();
    if (job.kind === "diag-fix" && job.state === "done") runDiagnose();
    if (job.kind === "check-updates" && job.state === "done") applyVersionCheck(job.result);
    if (job.kind === "update-hosts" && job.state === "done") renderHostsResult(job.result);
    if (job.kind === "download-update" && job.state === "done" && job.result) {
      const el = $("downloadInfo");
      if (el) {
        el.textContent = "Скачан архив " + job.result.tag + ": " + job.result.path + " · SHA-256 " + job.result.sha256;
      }
    }
  }
}

function scheduleJobPoll() {
  if (state.pollTimer) clearTimeout(state.pollTimer);
  state.pollTimer = setTimeout(pollJob, 450);
}

async function pollJob() {
  let job;
  try {
    job = await api("job");
  } catch (e) {
    scheduleJobPoll();
    return;
  }
  updateJob(job);
  if (job && job.state === "running") {
    scheduleJobPoll();
    return;
  }
  if (job) await finishJob(job);
}

async function finishJob(job) {
  if (job.state === "done") toast(job.title + " — готово", "ok");
  else if (job.state === "cancelled") toast(job.title + " — отменено", "warn");
  else if (job.state === "error") toast("Ошибка: " + (job.error || job.title), "fail");
  await refreshStatus(false);
  if (job.kind === "test") await refreshReports();
}

async function startAction(payload) {
  try {
    await api("action", payload);
    scheduleJobPoll();
    return true;
  } catch (e) {
    handleError(e);
    return false;
  }
}

/* ---------- navigation & events ---------- */

function switchTab(tab) {
  if (document.body.classList.contains("setup-mode")) return;
  document.querySelectorAll(".nav-btn").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
  document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t.id === "tab-" + tab));
  $("pageTitle").textContent = PAGE_TITLES[tab] || tab;
  if (tab === "strategies") refreshFakes();
  if (tab === "tests") refreshReports();
  if (tab === "sites") { refreshAutoHistory(); refreshStatus(false); }
  if (tab === "updates") refreshStatus(false);
  if (tab === "home") refreshStatus(false);
}

function wireEvents() {
  document.querySelectorAll(".nav-btn").forEach((b) => b.addEventListener("click", () => switchTab(b.dataset.tab)));
  $("btnRefresh").addEventListener("click", () => { refreshStatus(true); if (!inSetup()) refreshReports(); });
  $("btnSetup").addEventListener("click", () => {
    const root = $("setupRoot").value.trim();
    const info = (state.status && state.status.setupInfo) || {};
    openModal({
      title: "Скачать и установить дистрибутив?",
      text: "Последний релиз zapret-discord-youtube будет скачан с GitHub и распакован в папку\n" +
        (root || info.root || "") + "\n(папка должна быть пустой). " +
        (info.movingExes ? "Файлы zapretctl будут перенесены в " + info.home + ". " : "") +
        "После установки окно перезапустится.",
      okText: "Установить",
      cancelText: "Отмена",
      onOk: () => startAction({ type: "setup", root }),
    });
  });
  $("btnWelcomeInstall").addEventListener("click", () => $("btnInstall").click());
  $("btnWelcomeRun").addEventListener("click", () => $("btnRun").click());
  $("btnWelcomeTests").addEventListener("click", () => {
    const payload = testPayload();
    if (!payload) return;
    switchTab("tests");
    startAction(payload);
  });
  $("btnBannerTests").addEventListener("click", () => $("btnWelcomeTests").click());
  $("btnBannerDismiss").addEventListener("click", () => {
    state.settings.testsRecommended = false;
    $("testsBanner").classList.add("hidden");
    persistSettings();
  });
  $("startHidden").addEventListener("change", persistSettings);
  $("autoStart").addEventListener("change", async (ev) => {
    const on = ev.target.checked;
    try {
      await api("set-autostart", { enable: on });
      toast(on ? "Окно zapretctl будет открываться при входе в Windows" : "Автозапуск окна zapretctl выключен", "ok");
    } catch (e) {
      ev.target.checked = !on;
      handleError(e);
    }
  });
  $("btnElevate").addEventListener("click", async () => {
    try { await api("elevate"); toast("Запускаю от имени администратора…", "ok"); }
    catch (e) { handleError(e); }
  });

  $("mainStrategy").addEventListener("change", (ev) => selectStrategy(ev.target.value));
  $("btnRun").addEventListener("click", () => {
    if (!state.selected) return;
    if (serviceRunning()) {
      openModal({
        title: "Остановить службу и запустить вручную?",
        text: "Работает служба zapret. Для ручного запуска она будет остановлена и сама не поднимется. Вернуть её можно кнопкой «Запустить службу».",
        okText: "Остановить и запустить",
        cancelText: "Отмена",
        onOk: () => startAction({ type: "run", name: state.selected, stopService: true }),
      });
      return;
    }
    startAction({ type: "run", name: state.selected });
  });
  $("btnStop").addEventListener("click", () => startAction({ type: "stop" }));
  $("btnStartService").addEventListener("click", () => startAction({ type: "start-service" }));
  $("btnInstall").addEventListener("click", () => { if (state.selected) startAction({ type: "install", name: state.selected }); });
  $("btnUninstall").addEventListener("click", () => {
    openModal({
      title: "Удалить службу zapret?",
      text: "Служба будет остановлена и удалена из автозапуска. Текущий обход перестанет работать. Продолжить?",
      okText: "Удалить",
      cancelText: "Отмена",
      onOk: () => { startAction({ type: "uninstall" }); },
    });
  });

  $("gfButtons").addEventListener("click", async (ev) => {
    const btn = ev.target.closest("button[data-gf]");
    if (!btn) return;
    try {
      const f = await api("set-filter", { kind: "game", value: btn.dataset.gf });
      toast("Game Filter: " + f.game.status, "ok");
      await refreshStatus(false);
    } catch (e) { handleError(e); }
  });
  $("btnIpsetCycle").addEventListener("click", async () => {
    try {
      const f = await api("set-filter", { kind: "ipset", value: "cycle" });
      toast("IPSet Filter: " + f.ipset, "ok");
      await refreshStatus(false);
    } catch (e) { handleError(e); }
  });
  $("btnAutoToggle").addEventListener("click", async () => {
    try {
      const f = await api("set-filter", { kind: "autoupdate", value: "toggle" });
      toast("Auto-Update Check: " + (f.autoUpdate ? "enabled" : "disabled"), "ok");
      await refreshStatus(false);
    } catch (e) { handleError(e); }
  });

  for (const id of ["gfTcp", "gfUdp"]) $(id).addEventListener("input", () => editedFields.add(id));
  $("ytwsMode").addEventListener("change", () => editedFields.add("ytwsMode"));
  $("btnGfPorts").addEventListener("click", async () => {
    const g = (state.status && state.status.filters.game) || {};
    try {
      await api("set-filter", {
        kind: "game-ports",
        tcp: $("gfTcp").value.trim() || g.rangeTCP || "",
        udp: $("gfUdp").value.trim() || g.rangeUDP || "",
      });
      for (const id of ["gfTcp", "gfUdp"]) editedFields.delete(id);
      toast("Диапазоны портов Game Filter сохранены. Перезапустите zapret.", "ok");
      await refreshStatus(false);
    } catch (e) { handleError(e); }
  });
  $("btnYtwsApply").addEventListener("click", async () => {
    try {
      await api("set-filter", { kind: "youtube-ws", value: $("ytwsMode").value });
      editedFields.delete("ytwsMode");
      toast("YouTube WS: " + $("ytwsMode").value + ". Перезапустите zapret.", "ok");
      await refreshStatus(false);
    } catch (e) { handleError(e); }
  });

  $("btnOpenLogs").addEventListener("click", () => api("open-folder", { which: "logs" }).catch(handleError));
  $("btnShowLog").addEventListener("click", showWinwsLog);
  $("btnOpenReports").addEventListener("click", () => api("open-folder", { which: "reports" }).catch(handleError));
  $("btnOpenUpdates").addEventListener("click", () => api("open-folder", { which: "updates" }).catch(handleError));
  $("btnOpenRoot").addEventListener("click", () => api("open-folder", { which: "root" }).catch(handleError));

  $("strategySearch").addEventListener("input", renderStrategyList);
  $("fakeList").addEventListener("click", async (ev) => {
    const btn = ev.target.closest("button[data-fake-name]");
    if (!btn) return;
    const label = btn.dataset.fakeKind === "discord" ? "Discord" : "Game Filter";
    try {
      renderFakes(await api("set-fake", { kind: btn.dataset.fakeKind, value: btn.dataset.fakeName }));
      toast("Заготовка " + btn.dataset.fakeName + " теперь активна для " + label + ". Перезапустите zapret.", "ok");
    } catch (e) { handleError(e); }
  });

  $("testModeButtons").addEventListener("click", (ev) => {
    const btn = ev.target.closest("button[data-mode]");
    if (!btn) return;
    state.testMode = btn.dataset.mode;
    $("testModeButtons").querySelectorAll("button").forEach((b) => b.classList.toggle("active", b === btn));
    $("testHost").disabled = state.testMode !== "dpi";
  });
  $("testAll").addEventListener("change", () => {
    if (!$("testAll").checked && state.selectedTests.size === 0) {
      for (const s of state.strategies) state.selectedTests.add(s.name);
    }
    renderTestStrategies();
  });
  $("testStrategyList").addEventListener("change", (ev) => {
    const cb = ev.target.closest("input[type=checkbox]");
    if (!cb) return;
    if (cb.checked) state.selectedTests.add(cb.value);
    else state.selectedTests.delete(cb.value);
  });
  $("btnStartTests").addEventListener("click", () => {
    const payload = testPayload();
    if (!payload) return;
    if (serviceRunning()) {
      openModal({
        title: "Запустить тесты?",
        text: "На время тестов служба zapret будет остановлена — обход приостановится (все стратегии — примерно на 2–3 минуты). В конце служба запустится снова.",
        okText: "Запустить тесты",
        cancelText: "Отмена",
        onOk: () => startAction(payload),
      });
      return;
    }
    startAction(payload);
  });
  $("btnCancelTests").addEventListener("click", () => startAction({ type: "cancel" }));

  $("btnRefreshReports").addEventListener("click", refreshReports);
  $("reportsList").addEventListener("click", async (ev) => {
    const btn = ev.target.closest("button[data-report]");
    if (!btn) return;
    try {
      const r = await api("report", { name: btn.dataset.report });
      openModal({ title: "Отчёт: " + r.name, pre: r.content, okText: "Закрыть" });
    } catch (e) { handleError(e); }
  });

  $("btnCheckUpdates").addEventListener("click", () => startAction({ type: "check-updates" }));
  $("btnDownloadUpdate").addEventListener("click", () => startAction({ type: "download-update" }));
  $("btnUpdateIpset").addEventListener("click", () => startAction({ type: "update-ipset" }));
  $("btnUpdateLists").addEventListener("click", () => startAction({ type: "update-lists" }));
  $("btnAutoUpdate").addEventListener("click", () => startAction({ type: "auto-update" }));
  $("btnRollbackUpdate").addEventListener("click", () => {
    openModal({
      title: "Откатить последнее обновление?",
      text: "Файлы будут возвращены из резервной копии последнего автообновления. Для этого zapret будет временно остановлен. Продолжить?",
      okText: "Откатить",
      cancelText: "Отмена",
      onOk: () => { startAction({ type: "rollback-update" }); },
    });
  });
  $("btnSelfUpdate").addEventListener("click", () => {
    const au = state.status && state.status.appUpdate;
    openModal({
      title: "Обновить zapretctl?",
      text: (au && au.available ? "Будет установлена версия " + au.latest + ". " : "") + "После обновления окно перезапустится. Служба и движок продолжат работать.",
      okText: "Обновить",
      cancelText: "Отмена",
      onOk: () => { startAction({ type: "self-update" }); },
    });
  });
  $("btnSelfRollback").addEventListener("click", () => {
    openModal({
      title: "Вернуть прежнюю версию zapretctl?",
      text: "Файлы программы будут заменены версией, которая стояла до последнего обновления. После этого окно перезапустится.",
      okText: "Вернуть",
      cancelText: "Отмена",
      onOk: () => { startAction({ type: "self-rollback" }); },
    });
  });
  $("autoInstallUpdates").addEventListener("change", () => {
    state.autoUpdateAttempted = false;
    persistSettings();
  });
  ["testInit", "testTimeout", "testWorkers", "siteTimeout"].forEach((id) => $(id).addEventListener("change", persistSettings));
  $("siteAdd").addEventListener("change", persistSettings);
  $("btnTheme").addEventListener("click", () => {
    const light = !document.body.classList.contains("light");
    document.body.classList.toggle("light", light);
    $("btnTheme").textContent = light ? "Тёмная тема" : "Светлая тема";
    persistSettings();
  });
  $("btnHideTray").addEventListener("click", () => { api("hide-window").catch(handleError); });
  $("langSelect").addEventListener("change", (ev) => {
    setLanguage(ev.target.value);
    // До установки дистрибутива файла настроек нет: zapretctl запоминает
    // язык и сохранит его после установки.
    if (state.settingsReady) persistSettings();
    else api("set-settings", { settings: { lang: uiLang } }).catch(handleError);
  });
  $("btnFixSite").addEventListener("click", () => {
    const first = $("siteInput").value.split(/[\r\n,]+/).map((s) => s.trim()).filter(Boolean)[0];
    if (!first) {
      toast("Введите адрес сайта в поле выше", "warn");
      return;
    }
    $("siteFixResult").innerHTML = "";
    startAction({
      type: "fix-site",
      url: first,
      name: state.selected,
      timeout: parseFloat($("siteTimeout").value) || 10,
    });
  });
  $("btnCheckTargets").addEventListener("click", () => {
    startAction({
      type: "site-check-targets",
      add: $("siteAdd").checked,
      timeout: parseFloat($("siteTimeout").value) || 10,
    });
  });
  $("btnAutoHistory").addEventListener("click", refreshAutoHistory);
  $("autoHistoryList").addEventListener("click", (ev) => {
    const btn = ev.target.closest("button[data-auto-host]");
    if (!btn) return;
    const host = btn.dataset.autoHost;
    openModal({
      title: "Удалить авто-добавление?",
      text: "Домен " + host + " и связанные с ним авто-IP будут удалены из списков. Продолжить?",
      okText: "Удалить",
      cancelText: "Отмена",
      onOk: async () => {
        try {
          const r = await api("auto-remove", { host });
          toast(r.message || "Удалено", "ok");
          await refreshAutoHistory();
          await refreshStatus(false);
        } catch (e) { handleError(e); }
      },
    });
  });
  $("btnCheckSites").addEventListener("click", () => {
    const urls = $("siteInput").value.split(/[\r\n,]+/).map((s) => s.trim()).filter(Boolean);
    if (!urls.length) {
      toast("Введите хотя бы один адрес сайта", "warn");
      return;
    }
    $("siteResults").innerHTML = "";
    startAction({
      type: "site-check",
      urls,
      add: $("siteAdd").checked,
      timeout: parseFloat($("siteTimeout").value) || 10,
    });
  });
  $("btnCheckHosts").addEventListener("click", () => startAction({ type: "update-hosts", apply: false }));
  $("btnApplyHosts").addEventListener("click", () => {
    openModal({
      title: "Обновить блок в hosts?",
      text: "В системный hosts между служебными маркерами zapretctl будет добавлен блок записей Telegram/Discord (если блок уже стоит — заменится на месте). Прежний файл сохранится как hosts.zapretctl.bak. Действие требует прав администратора.",
      okText: "Обновить",
      cancelText: "Отмена",
      onOk: () => { startAction({ type: "update-hosts", apply: true }); },
    });
  });

  $("btnDiagnose").addEventListener("click", runDiagnose);
  $("btnFixTimestamps").addEventListener("click", () => confirmDiagFix("enable-timestamps"));
  $("btnClearDiscord").addEventListener("click", () => confirmDiagFix("clear-discord-cache"));
  $("btnSaveDiag").addEventListener("click", async () => {
    try {
      const r = await api("save-diagnostics");
      toast("Отчёт сохранён: " + r.path, "ok");
    } catch (e) { handleError(e); }
  });

  $("btnJobToggle").addEventListener("click", () => {
    const panel = $("jobPanel");
    panel.classList.toggle("collapsed");
    $("btnJobToggle").textContent = panel.classList.contains("collapsed") ? "Развернуть" : "Свернуть";
  });
  $("btnJobCancel").addEventListener("click", () => startAction({ type: "cancel" }));
  $("btnJobDismiss").addEventListener("click", async () => {
    try { await api("action", { type: "dismiss-job" }); updateJob(null); } catch (e) { handleError(e); }
  });

  $("modalOk").addEventListener("click", () => {
    const handler = modalHandler;
    closeModal();
    if (handler) handler();
  });
  $("modalCancel").addEventListener("click", closeModal);
  $("modal").addEventListener("click", (ev) => { if (ev.target === $("modal")) closeModal(); });
  document.addEventListener("keydown", (ev) => {
    if (ev.ctrlKey && ev.key >= "1" && ev.key <= "6") {
      ev.preventDefault();
      switchTab(TAB_ORDER[parseInt(ev.key, 10) - 1]);
    }
  });
}

/* ---------- init ---------- */

async function init() {
  i18nCompile();
  // До загрузки настроек — язык системы, чтобы окно не мигало чужим текстом.
  setLanguage(navigator.language && navigator.language.toLowerCase().startsWith("ru") ? "ru" : "en");
  wireEvents();
  if (!window.zret) {
    $("bridgeWarning").classList.remove("hidden");
    toast("Мост WebView2 недоступен", "fail");
    return;
  }
  try {
    // Сначала статус: до первой настройки доступны только установка и задача.
    const st = await api("status");
    applyStatus(st);
    const job = await api("job");
    updateJob(job);
    if (job && job.state === "running") scheduleJobPoll();
    if (!st.setup) {
      await loadStrategies();
      if (st.settings) applySettings(st.settings);
      await refreshReports();
      await refreshAutoHistory();
      setTimeout(maybeAutoUpdate, 1500);
      setInterval(() => { state.autoUpdateAttempted = false; maybeAutoUpdate(); }, 6 * 3600 * 1000);
    }
  } catch (e) {
    handleError(e);
  }
  setInterval(async () => {
    try { applyStatus(await api("status")); } catch (e) { /* мост может быть занят */ }
  }, 3000);
}

document.addEventListener("DOMContentLoaded", init);
