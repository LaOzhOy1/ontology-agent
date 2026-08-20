import { chromium } from "/Users/zhuzi/.npm/_npx/ac56acf9ae97d38a/node_modules/playwright/index.mjs";

const BASE = "http://127.0.0.1:5173";
const shots = "/Users/zhuzi/GolandProjects/ontofly/output/playwright";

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

// Select the if_else node to render its inspector.
await page.locator(".workflow-node.if_else").first().click();
await page.waitForSelector(".if-else-case-card", { timeout: 5000 });

const rowCount = await page.$$eval(".if-else-condition-row", (rows) =>
  rows.map((row) => Math.round(row.getBoundingClientRect().height)),
);
console.log("condition row heights (px):", rowCount.join(", "));
console.log("logic toggle visible:", await page.$$eval(".if-else-logic-toggle", (n) => n.length));
const routesHeader = page.locator(".if-else-routes-header");
console.log("routes header expanded:", await routesHeader.getAttribute("aria-expanded"));
console.log("routes summary:", await page.textContent(".if-else-routes-summary"));

await page.locator(".inspector").screenshot({ path: `${shots}/ifelse-01-compact.png` });

// Expand the routes section and screenshot again.
await routesHeader.click();
console.log("routes header after click:", await routesHeader.getAttribute("aria-expanded"));
await page.locator(".inspector").screenshot({ path: `${shots}/ifelse-02-routes-expanded.png` });

// Add a second condition to the first case: the logic toggle should appear.
const before = await page.$$eval(".if-else-logic-toggle", (n) => n.length);
await page.locator(".if-else-case-card .if-else-add-condition").first().click();
const after = await page.$$eval(".if-else-logic-toggle", (n) => n.length);
console.log("logic toggle before/after adding 2nd condition:", before, "/", after);
await page.locator(".inspector").screenshot({ path: `${shots}/ifelse-03-two-conditions.png` });

// Toggle the value mode button on the first condition row.
await page.locator(".if-else-condition-row .if-else-value-mode-toggle").first().click();
console.log("mode toggle label now:", await page.textContent(".if-else-condition-row .if-else-value-mode-toggle"));

if (consoleErrors.length) {
  console.log("CONSOLE ERRORS:", consoleErrors);
  process.exitCode = 1;
} else {
  console.log("no console errors");
}
await browser.close();
