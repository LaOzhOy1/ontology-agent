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

const ontologyRequests = [];
const mainRequests = [];
page.on("request", (request) => {
  const url = request.url();
  if (url.startsWith("http://127.0.0.1:8081")) ontologyRequests.push(`${request.method()} ${url.slice(23)}`);
  if (url.startsWith("http://127.0.0.1:8080")) mainRequests.push(`${request.method()} ${url.slice(23)}`);
});

await page.goto(BASE, { waitUntil: "networkidle" });

// 1. Ontology management view loads from the standalone service (8081).
await page.click("#openOntologyButton");
await page.waitForSelector("#ontologyView.active");
await page.waitForFunction(
  () => document.querySelector("#ontologyState")?.hidden === true || document.querySelector("#ontologyGraph svg"),
  null,
  { timeout: 10000 },
);
console.log("banner:", (await page.textContent("#archBanner")).replace(/\s+/g, " ").trim());
await page.screenshot({ path: `${shots}/p4-01-ontology-tab.png` });

// 2. Rules tab (empty store is fine — the list must render without errors).
await page.click("[data-ontology-tab=rules]");
await page.waitForTimeout(500);
console.log("rule list state:", (await page.textContent("#ruleListState") ?? "").trim());
console.log("rule cards:", await page.locator(".rule-card").count());
await page.screenshot({ path: `${shots}/p4-02-rules-tab.png` });

// 3. Back to the studio and open the first agent in the editor.
await page.click("#ontologyBackButton");
await page.waitForSelector("#spaceView.active");
await page.click(".agent-card .agent-open");
await page.waitForSelector("#editorView.active");
await page.click(".workflow-node.agent");
await page.waitForSelector(".ontology-binding-group", { timeout: 5000 });
await page.waitForFunction(
  () => document.querySelectorAll(".ontology-binding-group select")[0]?.options.length > 1,
  null,
  { timeout: 10000 },
);
const ontologyOptions = await page.$$eval(".ontology-binding-group select option", (nodes) => nodes.map((n) => n.value));
console.log("ontology options:", ontologyOptions);
await page.screenshot({ path: `${shots}/p4-03-binding-panel.png` });

// 4. Bind the ontology; mappings load from 8081 capabilities.
await page.selectOption(".ontology-binding-group select", "ontobiz-enterprise");
await page.waitForSelector(".ontology-binding-mapping", { timeout: 10000 });
const mappingIds = await page.$$eval(".ontology-binding-mapping span", (nodes) => nodes.map((n) => n.textContent));
console.log("mapping options:", mappingIds.slice(0, 5), `(${mappingIds.length} total)`);
await page.locator(".ontology-binding-mapping input").first().check();
await page.waitForTimeout(300);

// 5. The ontology-service MCP server is auto-attached with its 3 tools.
await page.waitForFunction(
  () => [...document.querySelectorAll(".capability-row strong")].some((n) => n.textContent.includes("本体语义服务") || n.textContent.includes("Ontology")),
  null,
  { timeout: 5000 },
);
const mcpCards = await page.$$eval(".capability-row", (rows) =>
  rows.map((row) => `${row.querySelector("strong")?.textContent} [tools: ${row.querySelectorAll(".capability-debug").length}]`),
);
console.log("capability rows:", mcpCards);
await page.screenshot({ path: `${shots}/p4-04-binding-selected.png` });

// 6. MCP picker also offers ontology-service explicitly (second capability
// field = MCP servers; the first is Skills).
await page.click(".capability-field >> nth=1 >> .capability-header-add");
await page.waitForSelector(".capability-picker", { timeout: 5000 });
console.log("picker title:", await page.textContent(".capability-picker-header h2"));
console.log("picker options:", await page.$$eval(".capability-picker-card", (nodes) => nodes.map((n) => `${n.querySelector("strong")?.textContent}${n.classList.contains("selected") ? " (selected)" : ""}`)));
await page.screenshot({ path: `${shots}/p4-05-mcp-picker.png` });
await page.click(".capability-picker .dialog-close");

// 7. Request routing summary.
console.log("--- ontology service (8081) requests ---");
for (const entry of [...new Set(ontologyRequests)]) console.log(" ", entry);
console.log("--- main service (8080) requests ---");
for (const entry of [...new Set(mainRequests)]) console.log(" ", entry);
const leaked = mainRequests.filter((entry) => entry.includes("/rules") || entry.includes("/ontologies"));
console.log("ontology/rule requests leaked to 8080:", leaked);

console.log("console errors:", consoleErrors);
await browser.close();
