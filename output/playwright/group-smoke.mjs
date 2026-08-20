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

// Open the first agent in the space view to reach the editor canvas.
await page.waitForSelector(".agent-card .agent-open", { timeout: 15000 });
await page.locator(".agent-card .agent-open").first().click();
await page.waitForSelector("#editorView.active .workflow-node", { timeout: 15000 });
console.log("editor open, nodes:", await page.$$eval(".workflow-node", (n) => n.length));

// 1. Create a group box via the toolbar button; it starts in title-edit mode.
await page.click("#addGroupButton");
await page.waitForSelector(".workflow-group .group-title-input", { timeout: 5000 });
await page.keyboard.type("准备阶段");
await page.keyboard.press("Enter");
await page.waitForSelector(".workflow-group .group-title", { timeout: 5000 });
console.log("group title:", await page.textContent(".workflow-group .group-title"));

const box = page.locator(".workflow-group");
const before = await box.evaluate((el) => ({
  transform: el.style.transform,
  width: el.style.width,
  height: el.style.height,
}));
console.log("initial:", JSON.stringify(before));

// 2. Drag the group body by (+120, +80) at 100% zoom.
const bb = await box.boundingBox();
await page.mouse.move(bb.x + bb.width / 2, bb.y + bb.height / 2);
await page.mouse.down();
await page.mouse.move(bb.x + bb.width / 2 + 120, bb.y + bb.height / 2 + 80, { steps: 8 });
await page.mouse.up();
const afterMove = await box.evaluate((el) => el.style.transform);
console.log("after move:", afterMove, "(changed:", afterMove !== before.transform, ")");

// 3. Resize via the bottom-right handle by (+100, +60).
const handle = page.locator(".workflow-group .group-resize-handle");
const hb = await handle.boundingBox();
await page.mouse.move(hb.x + hb.width / 2, hb.y + hb.height / 2);
await page.mouse.down();
await page.mouse.move(hb.x + hb.width / 2 + 100, hb.y + hb.height / 2 + 60, { steps: 8 });
await page.mouse.up();
const afterResize = await box.evaluate((el) => ({ width: el.style.width, height: el.style.height }));
console.log("after resize:", JSON.stringify(afterResize));

await page.screenshot({ path: `${shots}/group-01-created.png` });

// 4. Wait for autosave, then check the localStorage snapshot carries dsl.groups.
await page.waitForTimeout(2000);
const stored = await page.evaluate(() => JSON.parse(localStorage.getItem("ontoagent.demo.draft") ?? "null"));
const groups = stored?.payload?.groups ?? stored?.payload?.dsl?.groups ?? [];
console.log("persisted groups:", JSON.stringify(groups));
console.log("last save record:", JSON.stringify(stored?.saveHistory?.at(-1)));

// 5. Delete the group with the keyboard while it is selected.
await box.click();
await page.keyboard.press("Delete");
await page.waitForTimeout(300);
console.log("groups after delete:", await page.$$eval(".workflow-group", (n) => n.length));

if (consoleErrors.length) {
  console.log("CONSOLE ERRORS:", consoleErrors);
  process.exitCode = 1;
} else {
  console.log("no console errors");
}
await browser.close();
