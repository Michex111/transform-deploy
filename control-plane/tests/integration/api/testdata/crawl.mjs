// Opens the dashboard served by a control plane, signed in with the cookies given, and follows every link inside the
// organization and the account pages. It prints, as JSON, every API answer of 400 or more and every error the pages threw.
//   node crawl.mjs config.json
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require("playwright");
const cfg = JSON.parse(readFileSync(process.argv[2], "utf8"));
const base = new URL(cfg.base);

const browser = await chromium.launch();
const context = await browser.newContext();
await context.addCookies(cfg.cookies.map((c) => ({ name: c.name, value: c.value, domain: base.hostname, path: "/", httpOnly: true, sameSite: "Lax" })));
const page = await context.newPage();
const problems = [];
let current = "";
page.on("response", async (res) => {
  const u = new URL(res.url());
  if (u.origin !== base.origin || !u.pathname.startsWith("/api/") || res.status() < 400) return;
  let body = "";
  try { body = (await res.text()).slice(0, 300); } catch { /* gone */ }
  problems.push({ page: current, method: res.request().method(), path: u.pathname + u.search, status: res.status(), body });
});
page.on("pageerror", (e) => problems.push({ page: current, error: String(e.message ?? e).slice(0, 300) }));

// One page per route: ids and the like are numbered alike, so a list of a hundred items is visited once.
const shape = (p) => p.replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g, ":id");
const seen = new Set();
const queue = [...cfg.start];
const visited = [];
while (queue.length && visited.length < (cfg.max ?? 250)) {
  const path = queue.shift();
  if (seen.has(shape(path))) continue;
  seen.add(shape(path));
  current = path;
  visited.push(path);
  try {
    await page.goto(new URL(path, base).toString(), { waitUntil: "load", timeout: 20000 });
    // A page that follows a stream (live logs, events) is never idle: give it a moment, not forever.
    await page.waitForLoadState("networkidle", { timeout: 5000 }).catch(() => {});
  } catch (e) {
    problems.push({ page: path, error: "did not load: " + String(e.message).slice(0, 200) });
  }
  const links = await page.$$eval("a[href]", (as) => as.map((a) => a.getAttribute("href")));
  for (const href of links) {
    if (!href) continue;
    const u = new URL(href, new URL(path, base));
    if (u.origin !== base.origin) continue;
    if (!cfg.prefixes.some((p) => u.pathname === p || u.pathname.startsWith(p + "/"))) continue;
    if (!seen.has(shape(u.pathname))) queue.push(u.pathname);
  }
}
await browser.close();
process.stdout.write(JSON.stringify({ visited, problems }));
