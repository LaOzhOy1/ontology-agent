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

// 1. Home (studio) loads; back-to-AlitaSense link must stay hidden in local mode.
await page.goto(BASE, { waitUntil: "networkidle" });
await page.waitForSelector(".app-header .brand-name", { timeout: 10000 });
const backLinkHidden = await page.$eval("#backToAlitaSense", (el) => el.hidden);
console.log("back link hidden (local mode):", backLinkHidden);
console.log("header brand:", await page.textContent(".app-header .brand-name"));
await page.screenshot({ path: `${shots}/p5-01-home.png` });

// 2. Ontology management view opens (uses the standalone ontology service on 8081).
await page.click("#openOntologyButton");
await page.waitForSelector("#ontologyView.active", { timeout: 10000 });
await page.waitForTimeout(1500);
await page.screenshot({ path: `${shots}/p5-02-ontology.png` });

// 3. Agent list loaded from the main API (8080).
const agentCount = await page.$$eval(".agent-card, [data-agent-id]", (n) => n.length).catch(() => -1);
console.log("agent cards:", agentCount);

await browser.close();

if (consoleErrors.length) {
  console.error("console errors:\n" + consoleErrors.join("\n"));
  process.exit(1);
}
console.log("smoke OK, no console errors");
