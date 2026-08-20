import { chromium } from "/Users/zhuzi/.npm/_npx/ac56acf9ae97d38a/node_modules/playwright/index.mjs";

const BASE = "http://127.0.0.1:5173";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
page.on("pageerror", (error) => console.log("pageerror:", String(error)));

await page.goto(BASE, { waitUntil: "networkidle" });
await page.click(".agent-card .agent-open");
await page.waitForSelector("#editorView.active");
await page.click(".workflow-node.agent");
await page.waitForSelector(".ontology-binding-group", { timeout: 5000 });
await page.waitForFunction(
  () => document.querySelectorAll(".ontology-binding-group select")[0]?.options.length > 1,
  null,
  { timeout: 10000 },
);
await page.selectOption(".ontology-binding-group select", "ontobiz-enterprise");
await page.waitForSelector(".ontology-binding-mapping", { timeout: 10000 });
await page.locator(".ontology-binding-mapping input").first().check();
await page.waitForTimeout(300);

await page.click("#saveDraftButton");
await page.waitForFunction(
  () => !document.querySelector("#draftState")?.textContent.match(/未保存|Unsaved|待保存|Saving/i),
  null,
  { timeout: 10000 },
).catch(() => {});
await page.waitForTimeout(1500);
console.log("draft state:", await page.textContent("#draftState"));
await browser.close();
