import { chromium } from "/Users/zhuzi/.npm/_npx/ac56acf9ae97d38a/node_modules/playwright/index.mjs";

const BASE = "http://127.0.0.1:5173";

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const consoleErrors = [];
page.on("console", (msg) => {
  if (msg.type() === "error") consoleErrors.push(msg.text());
});
page.on("pageerror", (error) => consoleErrors.push(String(error)));

await page.goto(BASE, { waitUntil: "networkidle" });
await page.waitForSelector(".agent-card .agent-open", { timeout: 15000 });
await page.locator(".agent-card .agent-open").first().click();
await page.waitForSelector("#editorView.active .workflow-node", { timeout: 15000 });

// Create a group; it starts in title-edit mode. Escape to leave edit mode.
await page.click("#addGroupButton");
await page.waitForSelector(".workflow-group .group-title-input", { timeout: 5000 });
await page.keyboard.press("Escape");
await page.waitForSelector(".workflow-group .group-title", { timeout: 5000 });
console.log("title before rename:", await page.textContent(".workflow-group .group-title"));

// Double-click the title to rename.
await page.locator(".workflow-group .group-title").dblclick();
const editing = await page.$(".workflow-group .group-title-input");
console.log("edit input appeared after dblclick:", Boolean(editing));
if (editing) {
  await page.keyboard.type("准备阶段");
  await page.keyboard.press("Enter");
  await page.waitForSelector(".workflow-group .group-title", { timeout: 5000 });
  console.log("title after rename:", await page.textContent(".workflow-group .group-title"));
}

// Cleanup: remove the test group.
await page.locator(".workflow-group").click();
await page.keyboard.press("Delete");

if (consoleErrors.length) {
  console.log("CONSOLE ERRORS:", consoleErrors);
  process.exitCode = 1;
} else {
  console.log("no console errors");
}
await browser.close();
