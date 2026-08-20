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

// 1. Toolbar button shows the current binding.
console.log("toolbar button:", await page.textContent("#ontologyBindingButton"));

// 2. Agent node inspector must NOT contain the ontology binding card anymore.
await page.locator(".workflow-node.agent").first().click();
await page.waitForSelector("#configContent .config-group", { timeout: 5000 });
const labels = await page.$$eval("#configContent .config-group .config-group-label", (n) => n.map((x) => x.textContent));
console.log("inspector cards:", JSON.stringify(labels));
console.log("ontology card in inspector:", labels.some((l) => /ontology/i.test(l)));

// 3. Open the binding dialog from the toolbar.
await page.click("#ontologyBindingButton");
await page.waitForSelector(".ontology-binding-dialog", { timeout: 5000 });
await page.waitForSelector(".ontology-binding-dialog .ontology-binding-mappings", { timeout: 15000 });
const mappingCount = await page.$$eval(".ontology-binding-mapping", (n) => n.length);
console.log("dialog mapping options:", mappingCount);
await page.screenshot({ path: `${shots}/binding-01-dialog.png` });

// 4. Escape closes the dialog; button label unchanged.
await page.keyboard.press("Escape");
await page.waitForTimeout(300);
console.log("dialog closed:", (await page.$$(".ontology-binding-dialog")).length === 0);
console.log("toolbar button after close:", await page.textContent("#ontologyBindingButton"));

if (consoleErrors.length) {
  console.log("CONSOLE ERRORS:", consoleErrors);
  process.exitCode = 1;
} else {
  console.log("no console errors");
}
await browser.close();
