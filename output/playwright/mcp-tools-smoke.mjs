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

for (const agentNode of await page.locator(".workflow-node.agent").all()) {
  await agentNode.click();
  await page.waitForSelector("#configContent .config-group", { timeout: 5000 });
  const card = page.locator("#configContent .capability-row:has(.capability-tools-toggle)").first();
  if (!(await card.count())) continue;

  // Expand the parent MCP card if collapsed.
  const mcpCard = page.locator("#configContent .config-group", { has: page.locator(".capability-tools-toggle") }).first();
  if (await mcpCard.evaluate((el) => el.classList.contains("is-collapsed"))) {
    await mcpCard.locator(".config-group-header").click();
  }

  // Tools start collapsed.
  const tools = card.locator(".capability-tools");
  console.log("tools hidden initially:", await tools.evaluate((el) => el.hidden));
  await card.locator(".capability-tools-toggle").click();
  console.log("tools hidden after toggle:", await tools.evaluate((el) => el.hidden));
  const rows = await card.locator(".capability-tool-row").allTextContents();
  console.log("tool rows:", rows.length);
  const cardEl = await card.elementHandle();
  await cardEl.screenshot({ path: `${shots}/mcp-tools-expanded.png` });

  // Collapse again and confirm state survives an inspector re-render.
  await card.locator(".capability-tools-toggle").click();
  console.log("tools hidden after second toggle:", await tools.evaluate((el) => el.hidden));
  await card.locator(".capability-tools-toggle").click();
  await page.locator("#configContent input").first().dispatchEvent("input"); // force markDirty + re-render path
  await page.waitForTimeout(300);
  const stillExpanded = await page.locator("#configContent .capability-row:has(.capability-tools-toggle) .capability-tools")
    .first().evaluate((el) => !el.hidden);
  console.log("expanded survives re-render:", stillExpanded);
  break;
}

if (consoleErrors.length) {
  console.log("CONSOLE ERRORS:", consoleErrors);
  process.exitCode = 1;
} else {
  console.log("no console errors");
}
await browser.close();
