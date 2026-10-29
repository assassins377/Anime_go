// Мобильная проверка (L1): ширина документа <= 375px на ключевых страницах + скриншоты.
// Использует chrome-headless-shell из кэша Playwright (или CHROME=путь) через CDP, без npm-зависимостей (Node >= 22).
// Запуск: приложение на BASE (по умолчанию http://127.0.0.1:8081); OUT — каталог скриншотов.
import { spawn } from "node:child_process";
import { mkdirSync, writeFileSync, readdirSync, existsSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

const BASE = process.env.BASE || "http://127.0.0.1:8081";
const OUT = process.env.OUT || join(homedir(), "anime_go_screens");
// WIDTH — ширина вьюпорта (по умолчанию 375), PREFIX/SUFFIX — имя файла скриншота.
const W = Number(process.env.WIDTH || 375), H = W > 720 ? 900 : 812;
const PREFIX = process.env.PREFIX || "", SUFFIX = process.env.SUFFIX || "";
const pages = [
  ["age", "/age", false], ["home", "/", true], ["catalog", "/catalog", true],
  ["title", "/anime/lantern-after-rain", true], ["episode", "/anime/lantern-after-rain/episodes/1", true],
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
await send("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: W > 720 ? 1 : 2, mobile: W <= 720 }, s);
let fail = 0; const report = [];
for (const [name, path, adult] of pages) {
  await send("Network.clearBrowserCookies", {}, s);
  if (adult) await send("Network.setCookie", { name: "age_ok", value: "v1", url: BASE }, s);
  events.length = 0;
  await send("Page.navigate", { url: BASE + path }, s);
  for (let i = 0; i < 100 && !events.some((e) => e.method === "Page.loadEventFired"); i++) await sleep(50);
  const { result } = await send("Runtime.evaluate", { expression:
    "JSON.stringify({sw: document.documentElement.scrollWidth, cw: document.documentElement.clientWidth, h: document.documentElement.scrollHeight," +
    " wide: [...document.querySelectorAll('body *')].filter(e => e.getBoundingClientRect().right > document.documentElement.clientWidth + 1).slice(0,5).map(e => e.tagName + '.' + e.className)})",
    returnByValue: true }, s);
  const m = JSON.parse(result.value);
  const ok = m.sw <= W;
  if (!ok) fail = 1;
  const shot = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true,
    clip: { x: 0, y: 0, width: W, height: Math.min(m.h, 4000), scale: 1 } }, s);
  const file = join(OUT, `${PREFIX}${name}-${W}${SUFFIX}.png`);
  writeFileSync(file, Buffer.from(shot.data, "base64"));
  report.push(`${ok ? "OK  " : "FAIL"} ${name.padEnd(8)} ${path.padEnd(42)} scrollWidth=${m.sw} viewport=${m.cw}${ok ? "" : " шире: " + m.wide.join(", ")}  ${file}`);
}
console.log(report.join("\n"));
ws.close(); chrome.kill();
process.exit(fail);
