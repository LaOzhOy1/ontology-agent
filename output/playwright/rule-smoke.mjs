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

// 1. Open ontology management view from the space header.
await page.click("#openOntologyButton");
await page.waitForSelector("#ontologyView.active");
await page.click("[data-ontology-tab=rules]");
await page.waitForSelector(".rule-card", { timeout: 5000 });
await page.screenshot({ path: `${shots}/rule-01-list.png` });

// 2. Open the existing rule in the editor.
await page.click(".rule-card");
await page.waitForSelector("#ruleEditorForm:not([hidden])");
console.log("editor title:", await page.textContent("#ruleEditorTitle"));
console.log("name value:", await page.inputValue("#ruleNameInput"));
console.log("config hint:", await page.textContent("#ruleConfigFields"));
await page.screenshot({ path: `${shots}/rule-02-edit.png` });

// 3. Toggle status from the card.
const beforeMeta = await page.textContent(".rule-card-meta");
const expectedStatus = beforeMeta.includes("inactive") ? "active" : "inactive";
await page.click(".rule-card .rule-card-toggle");
await page.waitForFunction(
  (expected) => document.querySelector(".rule-card-meta")?.textContent.includes(expected),
  expectedStatus,
  { timeout: 5000 },
);
console.log("toggled meta:", await page.textContent(".rule-card-meta"));

// 4. New rule: dynamic config fields per type.
await page.click("#newRuleButton");
await page.selectOption("#ruleTypeSelect", "add_projection");
const configLabels = await page.$$eval("#ruleConfigFields .rule-config-field > span", (nodes) =>
  nodes.map((node) => node.textContent),
);
console.log("add_projection fields:", configLabels);
await page.selectOption("#ruleTypeSelect", "inject_filter");
console.log(
  "inject_filter fields:",
  await page.$$eval("#ruleConfigFields .rule-config-field > span", (nodes) => nodes.map((node) => node.textContent)),
);
await page.selectOption("#ruleTypeSelect", "hide_path");
console.log("hide_path config html:", (await page.textContent("#ruleConfigFields")).trim());

// 5. Create a rule through the form.
await page.selectOption("#ruleTypeSelect", "forbid_filter");
await page.fill("#ruleNameInput", "UI 创建的规则");
await page.fill("#rulePriorityInput", "7");
await page.click("#addRuleTargetIRI");
await page.fill("#ruleTargetIRIList input", "http://example.com/onto#salary");
await page.fill("#ruleConfigFields input", "薪资列禁止过滤");
await page.screenshot({ path: `${shots}/rule-03-new-form.png` });
await page.click("#ruleEditorForm button[type=submit]");
await page.waitForFunction(
  () => [...document.querySelectorAll(".rule-card-main strong")].some((node) => node.textContent === "UI 创建的规则"),
  null,
  { timeout: 5000 },
);
console.log("cards after save:", await page.$$eval(".rule-card-main strong", (nodes) => nodes.map((n) => n.textContent)));

// 6. Preview without ontology_id surfaces the backend error toast.
await page.click("#rulePreviewButton");
await page.waitForSelector("#toast:not([hidden])", { timeout: 5000 });
console.log("preview toast:", await page.textContent("#toast"));

// 7. Permission tab placeholder.
await page.click("[data-ontology-tab=permission]");
await page.waitForSelector("[data-ontology-panel=permission].active");
console.log("permission panel:", (await page.textContent("[data-ontology-panel=permission]")).trim());
await page.screenshot({ path: `${shots}/rule-04-permission.png` });

// 8. Ontology tab placeholder.
await page.click("[data-ontology-tab=ontology]");
console.log("ontology panel active:", await page.waitForSelector("[data-ontology-panel=ontology].active").then(() => true));

// 9. Delete the created rule.
await page.click("[data-ontology-tab=rules]");
await page.click(".rule-card:has-text('UI 创建的规则')");
page.on("dialog", (dialog) => dialog.accept());
await page.click("#ruleDeleteButton");
await page.waitForFunction(
  () => ![...document.querySelectorAll(".rule-card-main strong")].some((node) => node.textContent === "UI 创建的规则"),
  null,
  { timeout: 5000 },
);
console.log("cards after delete:", await page.$$eval(".rule-card-main strong", (nodes) => nodes.map((n) => n.textContent)));

// 10. English locale sanity check.
await page.selectOption("#ontologyView .language-switcher", "en-US");
await page.waitForTimeout(300);
console.log("en tab label:", await page.textContent("[data-ontology-tab=permission]"));
await page.screenshot({ path: `${shots}/rule-05-en.png` });

console.log("console errors:", consoleErrors);
await browser.close();
