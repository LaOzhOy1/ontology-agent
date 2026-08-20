import { chromium } from "/Users/zhuzi/.npm/_npx/ac56acf9ae97d38a/node_modules/playwright/index.mjs";

const BASE = "http://127.0.0.1:5173";
const shots = "/Users/zhuzi/GolandProjects/ontofly/output/playwright";

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });

await page.goto(BASE, { waitUntil: "networkidle" });
await page.waitForSelector(".agent-card .agent-open", { timeout: 15000 });
await page.locator(".agent-card .agent-open").first().click();
await page.waitForSelector("#editorView.active .workflow-node", { timeout: 15000 });

let captured = false;
for (const agentNode of await page.locator(".workflow-node.agent").all()) {
  await agentNode.click();
  await page.waitForSelector("#configContent .config-group", { timeout: 5000 });
  const found = await page.evaluate(() => {
    const toggles = [...document.querySelectorAll("#configContent .capability-tools-toggle")];
    const toggle = toggles.find((el) => (el.getAttribute("title") ?? "").match(/(^|\D)3(\D|$)/));
    if (!toggle) return false;
    const card = toggle.closest(".config-group");
    if (card.classList.contains("is-collapsed")) card.querySelector(".config-group-header").click();
    card.scrollIntoView({ block: "nearest" });
    card.dataset.shotTarget = "1";
    return true;
  });
  if (!found) continue;

  const card = page.locator('#configContent .config-group[data-shot-target="1"]');
  await page.waitForTimeout(200);
  await card.screenshot({ path: `${shots}/mcp-svc-collapsed.png` });
  await page.evaluate(() => {
    const card = document.querySelector('#configContent .config-group[data-shot-target="1"]');
    card.querySelector(".capability-tools-toggle").click();
  });
  await page.waitForTimeout(150);
  await card.screenshot({ path: `${shots}/mcp-svc-expanded.png` });
  console.log("captured collapsed + expanded");
  captured = true;
  break;
}
if (!captured) console.log("no 3-tool service card found");
await browser.close();
