import { chromium } from "/Users/zhuzi/.npm/_npx/ac56acf9ae97d38a/node_modules/playwright/index.mjs";

const BASE = "http://127.0.0.1:5173";
const shots = "/Users/zhuzi/GolandProjects/ontofly/output/playwright";

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const consoleErrors = [];
page.on("console", (msg) => {
  if (msg.type() === "error") consoleErrors.push(msg.text());
});
page.on("pageerror", (error) => consoleErrors.push(String(error)));

await page.goto(BASE, { waitUntil: "networkidle" });
await page.waitForSelector(".agent-card .agent-open", { timeout: 15000 });
await page.locator(".agent-card .agent-open").first().click();
await page.waitForSelector("#editorView.active .workflow-node", { timeout: 15000 });

let opened = false;
for (const agentNode of await page.locator(".workflow-node.agent").all()) {
  await agentNode.click();
  await page.waitForSelector("#configContent .config-group", { timeout: 5000 });
  const expanded = await page.evaluate(() => {
    const toggles = [...document.querySelectorAll("#configContent .capability-tools-toggle")];
    const toggle = toggles.find((el) => (el.getAttribute("title") ?? "").match(/(^|\D)3(\D|$)/));
    if (!toggle) return false;
    const card = toggle.closest(".config-group");
    if (card.classList.contains("is-collapsed")) card.querySelector(".config-group-header").click();
    toggle.click();
    return true;
  });
  if (!expanded) continue;

  // Open debug for the first visible tool row (inside the expanded card).
  await page.evaluate(() => {
    const rows = [...document.querySelectorAll("#configContent .capability-tools:not([hidden]) .capability-tool-row")];
    rows[0]?.querySelector(".capability-debug").click();
  });
  await page.waitForSelector(".tool-debug-dialog", { timeout: 5000 });
  console.log("title:", await page.textContent(".tool-debug-heading h2"));
  console.log("params doc:", await page.$$eval(".tool-debug-param-name", (n) => n.map((x) => x.textContent.trim())));
  console.log("prefilled args:", await page.inputValue(".tool-debug-json"));
  await page.screenshot({ path: `${shots}/debug-03-with-params.png` });

  // Run with a real question (MCP tool may 400 — that's the known backend gap).
  await page.fill(".tool-debug-json", JSON.stringify({ question: "查一下企业基本信息" }, null, 2));
  await page.click(".tool-debug-dialog .button.primary");
  await page.waitForFunction(() => !document.querySelector(".tool-debug-dialog .button.primary")?.disabled, { timeout: 30000 });
  console.log("result head:", (await page.textContent(".tool-debug-result")).slice(0, 100).replace(/\n/g, " "));
  opened = true;
  break;
}
if (!opened) console.log("no debuggable tool found");

if (consoleErrors.length) console.log("console errors (api 400 expected for MCP tools):", consoleErrors.length);
await browser.close();
