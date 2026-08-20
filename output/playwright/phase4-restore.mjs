import { chromium } from "/Users/zhuzi/.npm/_npx/ac56acf9ae97d38a/node_modules/playwright/index.mjs";

// Restore the default agent draft to its unbound state after the save check.
const BASE = "http://127.0.0.1:5173";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
await page.goto(BASE, { waitUntil: "networkidle" });
await page.click(".agent-card .agent-open");
await page.waitForSelector("#editorView.active");
await page.click(".workflow-node.agent");
await page.waitForSelector(".ontology-binding-group select", { timeout: 10000 });
await page.selectOption(".ontology-binding-group select", "");
await page.waitForTimeout(500);
await page.click("#saveDraftButton");
await page.waitForTimeout(1500);
console.log("draft state:", await page.textContent("#draftState"));
await browser.close();
