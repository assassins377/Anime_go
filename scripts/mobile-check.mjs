// Адаптивная проверка: нет горизонтальной прокрутки на ключевых страницах при всех ширинах + скриншоты.
// WIDTHS=1440,1280,1024,768,390,375 (по умолчанию). Ширины <= 480 эмулируют реальный телефон
// (iPhone: deviceScaleFactor 3, isMobile, touch, мобильный User-Agent). TITLE=slug тайтла для страниц title/episode.
// Использует chrome-headless-shell из кэша Playwright (или CHROME=путь) через CDP, без npm-зависимостей (Node >= 22).
// Запуск: приложение на BASE (по умолчанию http://127.0.0.1:8081); OUT — каталог скриншотов.
import { spawn } from "node:child_process";
import { mkdirSync, writeFileSync, readdirSync, existsSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

const BASE = process.env.BASE || "http://127.0.0.1:8081";
const OUT = process.env.OUT || join(homedir(), "anime_go_screens");
// WIDTH — ширина вьюпорта (по умолчанию 375), PREFIX/SUFFIX — имя файла скриншота.
const WIDTHS = (process.env.WIDTHS || process.env.WIDTH || "1440,1280,1024,768,390,375").split(",").map(Number);
const TITLE = process.env.TITLE || "fullmetal-alchemist-brotherhood";
const MOBILE_UA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1";
const PREFIX = process.env.PREFIX || "", SUFFIX = process.env.SUFFIX || "";
const pages = [
  ["age", "/age", false], ["home", "/", true], ["catalog", "/catalog", true],
  ["title", `/anime/${TITLE}`, true], ["episode", `/anime/${TITLE}/episodes/1`, true],
  ["genres", "/genres", true], ["search", "/search?q=%D0%BB", true], ["help", "/help", false], ["404", "/anime/no-such", true],
];

function findChrome() {
  if (process.env.CHROME) return process.env.CHROME;
  const base = join(homedir(), ".cache/ms-playwright");
  for (const d of existsSync(base) ? readdirSync(base).sort().reverse() : []) {
    for (const p of [join(base, d, "chrome-headless-shell-linux64/chrome-headless-shell"), join(base, d, "chrome-linux/chrome")]) {
      if (existsSync(p)) return p;
    }
  }
  throw new Error("Chromium не найден: задайте CHROME=путь");
}

const port = 9300 + Math.floor(Math.random() * 500);
const chrome = spawn(findChrome(), ["--headless", `--remote-debugging-port=${port}`, "--no-sandbox", "--disable-gpu", "--no-first-run",
  `--user-data-dir=/tmp/goanime-chrome-${port}`, "about:blank"], { stdio: "ignore" });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let ver;
for (let i = 0; i < 50 && !ver; i++) { try { ver = await (await fetch(`http://127.0.0.1:${port}/json/version`)).json(); } catch { await sleep(200); } }
if (!ver) { chrome.kill(); throw new Error("Chromium не запустился"); }

const ws = new WebSocket(ver.webSocketDebuggerUrl);
await new Promise((r) => ws.addEventListener("open", r, { once: true }));
let id = 0; const wait = new Map(); const events = [];
ws.addEventListener("message", (m) => {
  const d = JSON.parse(m.data);
  if (d.id && wait.has(d.id)) { wait.get(d.id)(d); wait.delete(d.id); } else events.push(d);
});
const send = (method, params = {}, sessionId) => new Promise((res, rej) => {
  const i = ++id; wait.set(i, (d) => (d.error ? rej(new Error(method + ": " + d.error.message)) : res(d.result)));
  ws.send(JSON.stringify({ id: i, method, params, sessionId }));
});

mkdirSync(OUT, { recursive: true });
const { targetId } = await send("Target.createTarget", { url: "about:blank" });
const { sessionId: s } = await send("Target.attachToTarget", { targetId, flatten: true });
await send("Page.enable", {}, s);
await send("Network.enable", {}, s);
let fail = 0; const report = [];
for (const W of WIDTHS) {
const H = W > 720 ? 900 : 844, phone = W <= 480;
await send("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: phone ? 3 : 1, mobile: phone }, s);
await send("Emulation.setTouchEmulationEnabled", { enabled: phone, maxTouchPoints: phone ? 5 : 1 }, s);
await send("Emulation.setUserAgentOverride", { userAgent: phone ? MOBILE_UA : ver["User-Agent"].replace("HeadlessChrome", "Chrome") }, s);
for (const [name, path, adult] of pages) {
  await send("Network.clearBrowserCookies", {}, s);
  if (adult) await send("Network.setCookie", { name: "age_ok", value: "v1", url: BASE }, s);
  events.length = 0;
  await send("Page.navigate", { url: BASE + path }, s);
  for (let i = 0; i < 100 && !events.some((e) => e.method === "Page.loadEventFired"); i++) await sleep(50);
  // Ленивые картинки грузим сразу, ждём загрузки; битые картинки — ошибка.
  await send("Runtime.evaluate", { expression: "Promise.all([...document.images].map(i => { i.loading = 'eager'; return i.complete ? 0 : new Promise(r => { i.onload = i.onerror = r; setTimeout(r, 5000); }); }))", awaitPromise: true }, s);
  const { result } = await send("Runtime.evaluate", { expression:
    "JSON.stringify({broken: [...document.images].filter(i => !i.naturalWidth).map(i => i.getAttribute('src')).slice(0,3), vp: !!document.querySelector('meta[name=viewport][content*=device-width]'), sw: document.documentElement.scrollWidth, cw: document.documentElement.clientWidth, h: document.documentElement.scrollHeight," +
    " wide: [...document.querySelectorAll('body *')].filter(e => e.getBoundingClientRect().right > document.documentElement.clientWidth + 1).slice(0,5).map(e => e.tagName + '.' + e.className)})",
    returnByValue: true }, s);
  const m = JSON.parse(result.value);
  const ok = m.sw <= m.cw && m.vp && m.broken.length === 0;
  if (m.broken.length) m.wide.unshift("битые img: " + m.broken.join(" "));
  if (!ok) fail = 1;
  const shot = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true,
    clip: { x: 0, y: 0, width: W, height: Math.min(m.h, 4000), scale: phone ? 1 / 3 : 1 } }, s);
  const file = join(OUT, `${PREFIX}${name}-${W}${SUFFIX}.png`);
  writeFileSync(file, Buffer.from(shot.data, "base64"));
  if (!m.vp) m.wide.unshift("нет meta viewport");
  report.push(`${ok ? "OK  " : "FAIL"} ${name.padEnd(8)} ${path.padEnd(42)} scrollWidth=${m.sw} viewport=${m.cw}${ok ? "" : " шире: " + m.wide.join(", ")}  ${file}`);
}
}
console.log(report.join("\n"));
ws.close(); chrome.kill();
process.exit(fail);
