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
await page.click("#openOntologyButton");
await page.waitForSelector("#ontologyView.active");

// 1. Ontology tab (default): banner + force graph render.
await page.waitForSelector("#ontologyGraph svg .graph-node", { timeout: 20000 });
await page.waitForSelector(".arch-stage", { timeout: 5000 });
await page.waitForTimeout(1800); // let the force layout settle
console.log("banner stages:", await page.$$eval(".arch-stage-name", (n) => n.map((x) => x.textContent)));
console.log("banner counts:", await page.$$eval(".arch-stage-count", (n) => n.map((x) => x.textContent)));
console.log("ontology nodes:", await page.$$eval("#ontologyGraph .graph-node", (n) => n.length));

// 2. Node click -> detail panel; search highlight.
await page.locator("#ontologyGraph .graph-node circle").first().click({ force: true });
await page.waitForSelector("#ontologyDetail .graph-detail-head", { timeout: 5000 });
console.log("detail title:", await page.textContent("#ontologyDetail h3"));
await page.fill("#ontologySearch", "Business");
await page.waitForTimeout(300);
console.log("dimmed nodes after search:", await page.$$eval("#ontologyGraph .graph-node.dimmed", (n) => n.length));
await page.fill("#ontologySearch", "");
await page.screenshot({ path: `${shots}/onto-01-ontology-force.png` });

// 3. Raw TTL view toggle.
await page.click("#ontologyTTLToggle");
await page.waitForSelector("#ontologyTTLView:not([hidden])");
console.log("ttl head:", (await page.textContent("#ontologyTTLView")).slice(0, 80).replace(/\n/g, " "));
await page.screenshot({ path: `${shots}/onto-02-ttl.png` });
await page.click("#ontologyTTLToggle");

// 4. Mapping tab bipartite graph.
await page.click("[data-ontology-tab=mapping]");
await page.waitForSelector("#mappingGraph svg .mapping-link", { timeout: 10000 });
console.log("mapping tables:", await page.$$eval("#mappingGraph .mapping-table", (n) => n.length));
console.log("mapping links:", await page.$$eval("#mappingGraph .mapping-link", (n) => n.length));
console.log("mapping joins:", await page.$$eval("#mappingGraph .mapping-join", (n) => n.length));
await page.screenshot({ path: `${shots}/onto-03-mapping.png` });

// 5. Capability tab + rule-enhanced toggle.
await page.click("[data-ontology-tab=capability]");
await page.waitForSelector("#capabilityGraph svg .cap-node", { timeout: 10000 });
await page.waitForTimeout(1500);
const rawNodes = await page.$$eval("#capabilityGraph .cap-node", (n) => n.length);
console.log("capability nodes (raw):", rawNodes);
await page.locator("#capabilityGraph .cap-node:not(.stub) circle").first().click({ force: true });
await page.waitForSelector("#capabilityDetail .projection-table", { timeout: 5000 });
console.log("projection rows:", await page.$$eval("#capabilityDetail .projection-table tr", (n) => n.length));
await page.screenshot({ path: `${shots}/onto-04-capability.png` });

await page.check("#applyRulesToggle");
await page.waitForSelector("#appliedRulesBadge:not([hidden])", { timeout: 10000 });
await page.waitForTimeout(1600);
const enhancedNodes = await page.$$eval("#capabilityGraph .cap-node", (n) => n.length);
console.log("capability nodes (enhanced):", enhancedNodes, "badge:", await page.textContent("#appliedRulesBadge"));
await page.screenshot({ path: `${shots}/onto-05-capability-enhanced.png` });
if (enhancedNodes >= rawNodes) console.log("WARN: enhanced graph did not hide the smoke-rule class");

// 6. Rules tab: graph picker fills target_iris.
await page.click("[data-ontology-tab=rules]");
await page.click("#newRuleButton");
await page.selectOption("#ruleTypeSelect", "hide_capability");
await page.click("#pickRuleTargetIRI");
await page.waitForSelector("#graphPickDialog:not([hidden])");
await page.waitForSelector("#graphPickCanvas svg .cap-node", { timeout: 10000 });
await page.waitForTimeout(500); // let the backdrop fade-in finish before the shot
await page.screenshot({ path: `${shots}/onto-06-picker.png` });
await page.click("#graphPickList .graph-pick-item");
await page.click("#graphPickConfirm");
await page.waitForSelector("#graphPickDialog", { state: "hidden" });
const pickedIRI = await page.inputValue("#ruleTargetIRIList input");
console.log("picked target IRI:", pickedIRI);
if (!pickedIRI) throw new Error("picker did not fill target_iris");
await page.screenshot({ path: `${shots}/onto-07-rule-target-filled.png` });
await page.click("#ruleCancelButton");

console.log("console errors:", consoleErrors);
await browser.close();
if (consoleErrors.length) process.exit(1);
