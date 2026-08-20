import { chromium } from "/Users/zhuzi/.npm/_npx/ac56acf9ae97d38a/node_modules/playwright/index.mjs";

const BASE = "http://127.0.0.1:5173";

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });

await page.goto(BASE, { waitUntil: "networkidle" });
await page.waitForSelector(".agent-card .agent-open", { timeout: 15000 });
await page.locator(".agent-card .agent-open").first().click();
await page.waitForSelector("#editorView.active .workflow-node", { timeout: 15000 });

await page.locator(".workflow-node.if_else").first().click();
await page.waitForSelector(".if-else-case-card", { timeout: 5000 });

const firstCase = page.locator(".if-else-case-card").first();

// 1. Remove the extra condition added by the smoke test (keep exactly one).
let rows = await firstCase.locator(".if-else-condition-row").count();
while (rows > 1) {
  await firstCase.locator(".if-else-condition-row .if-else-remove-condition").last().click();
  rows = await firstCase.locator(".if-else-condition-row").count();
}
console.log("conditions in first case after cleanup:", rows);

// 2. Restore the first condition to literal mode with the original value "safe".
const row = firstCase.locator(".if-else-condition-row").first();
const toggle = row.locator(".if-else-value-mode-toggle");
if ((await toggle.textContent()) === "{x}") await toggle.click();
const literal = row.locator(".if-else-literal");
await literal.fill("safe");
await literal.dispatchEvent("change");
console.log("condition restored: operator =", await row.locator(".if-else-operator").inputValue(),
  ", value =", await row.locator(".if-else-literal").inputValue());

// Let autosave flush the restored state.
await page.waitForTimeout(2500);
console.log("done");
await browser.close();
