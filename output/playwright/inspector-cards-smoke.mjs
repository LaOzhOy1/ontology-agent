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

// Select an agent node to render the full inspector.
await page.locator(".workflow-node.agent").first().click();
await page.waitForSelector("#configContent .config-group", { timeout: 5000 });

const groups = await page.$$eval("#configContent .config-group", (cards) =>
  cards.map((card) => ({
    label: card.querySelector(".config-group-label")?.textContent,
    meta: card.querySelector(".config-group-meta")?.textContent,
    collapsible: card.classList.contains("is-collapsible"),
    collapsed: card.classList.contains("is-collapsed"),
  })),
);
console.log(JSON.stringify(groups, null, 1));
await page.locator(".inspector").screenshot({ path: `${shots}/inspector-01-cards.png` });

// Skills card: click its header "+" — must open the picker, NOT toggle collapse.
const skillsCard = page.locator("#configContent .config-group", { hasText: "Skills" }).first();
const skillsCollapsedBefore = await skillsCard.evaluate((el) => el.classList.contains("is-collapsed"));
await skillsCard.locator(".capability-header-add").click();
const pickerOpen = await page.$(".capability-picker, [class*=picker]");
const skillsCollapsedAfter = await skillsCard.evaluate((el) => el.classList.contains("is-collapsed"));
console.log("skills card collapsed before/after + click:", skillsCollapsedBefore, "/", skillsCollapsedAfter,
  "| picker opened:", Boolean(pickerOpen));
if (pickerOpen) await page.keyboard.press("Escape");

// HITL card: header-only (no chevron), switch toggles.
const hitlCard = page.locator("#configContent .config-group", { hasText: "Human in the loop" }).first();
console.log("hitl chevron count:", await hitlCard.locator(".config-group-toggle").count());
const hitlBefore = await hitlCard.locator(".toggle-switch").getAttribute("aria-checked");
await hitlCard.locator(".toggle-switch").click();
const hitlAfter = await page.locator("#configContent .config-group", { hasText: "Human in the loop" })
  .first().locator(".toggle-switch").getAttribute("aria-checked");
console.log("hitl switch:", hitlBefore, "->", hitlAfter);
// Toggle back to keep the draft unchanged.
await page.locator("#configContent .config-group", { hasText: "Human in the loop" })
  .first().locator(".toggle-switch").click();

await page.locator(".inspector").screenshot({ path: `${shots}/inspector-02-cards-bottom.png` });

if (consoleErrors.length) {
  console.log("CONSOLE ERRORS:", consoleErrors);
  process.exitCode = 1;
} else {
  console.log("no console errors");
}
await browser.close();
