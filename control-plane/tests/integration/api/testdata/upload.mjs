// Uploads a file through the dashboard's store page, signed in with the cookies given, and prints what the control plane
// answered to the upload as JSON: {status, contentType, body}.
//   node upload.mjs config.json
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
await page.goto(new URL(cfg.page, base).toString(), { waitUntil: "load" });
const input = page.getByLabel("Upload files");
await input.waitFor({ state: "attached", timeout: 20000 });
const answered = page.waitForResponse((r) => r.request().method() === "PUT" && new URL(r.url()).pathname.endsWith("/blobs"), { timeout: 60000 });
await input.setInputFiles({ name: cfg.name, mimeType: "application/x-test", buffer: Buffer.alloc(cfg.size, "z") });
const res = await answered;
const out = { status: res.status(), contentType: res.request().headers()["content-type"], body: (await res.text()).slice(0, 400) };
await page.getByText(cfg.name).first().waitFor({ timeout: 20000 }).catch(() => (out.listed = false));
await browser.close();
process.stdout.write(JSON.stringify(out));
