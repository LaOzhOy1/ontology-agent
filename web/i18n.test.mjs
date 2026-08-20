import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { hasMessage, setLocale, supportedLocales, t } from "./i18n.js";
import { applicationType, listMCPServers, listSkills, nodeDefinition, setUICatalog } from "./ui-catalog.js";

test("fixed UI copy covers every statically referenced translation key", async () => {
  const sources = await Promise.all(["app.js", "builder-view.js", "index.html", "variable-picker.js", "rule-config.js", "ontology-binding.js"].map((name) => readFile(new URL(name, import.meta.url), "utf8")));
  const keys = new Set();
  for (const source of sources) {
    for (const match of source.matchAll(/\bt\(["']([^"']+)["']/g)) keys.add(match[1]);
    for (const match of source.matchAll(/data-i18n(?:-[a-z-]+)?=["']([^"']+)["']/g)) keys.add(match[1]);
  }
  for (const locale of supportedLocales()) {
    const missing = [...keys].filter((key) => !hasMessage(locale, key));
    assert.deepEqual(missing, [], `${locale} is missing translation keys`);
  }
});

test("translations interpolate and switch between Chinese and English", () => {
  setLocale("zh-CN");
  assert.equal(t("canvas.nodeCount", { count: 3 }), "3 个节点");
  setLocale("en-US");
  assert.equal(t("canvas.nodeCount", { count: 3 }), "3 nodes");
});

test("backend UI catalog localizes application, node, Skill, server, and tool metadata", () => {
  setUICatalog({
    default_locale: "zh-CN",
    application_types: [{ id: "chatflow", name: { "zh-CN": "对话流", "en-US": "Chatflow" }, description: { "zh-CN": "对话应用", "en-US": "Conversation app" } }],
    node_types: [{ id: "agent", name: { "zh-CN": "智能体", "en-US": "Agent" }, default_name: { "zh-CN": "智能体", "en-US": "Agent" }, short_description: { "zh-CN": "推理", "en-US": "Inference" }, description: { "zh-CN": "调用模型", "en-US": "Calls a model" } }],
    skills: [{ id: "clock", name: { "zh-CN": "时钟", "en-US": "Clock" }, description: { "zh-CN": "返回时间", "en-US": "Returns time" } }],
    mcp_servers: [{ id: "demo", name: { "zh-CN": "演示服务", "en-US": "Demo Server" }, description: { "zh-CN": "本地服务", "en-US": "Local server" }, tools: [{ id: "echo", name: { "zh-CN": "回显", "en-US": "Echo" }, description: { "zh-CN": "返回文本", "en-US": "Returns text" } }] }],
  });

  setLocale("zh-CN");
  assert.equal(applicationType("chatflow").label, "对话流");
  assert.equal(nodeDefinition("agent").detail, "调用模型");
  assert.equal(listSkills()[0].label, "时钟");
  assert.equal(listMCPServers()[0].tools[0].label, "回显");

  setLocale("en-US");
  assert.equal(applicationType("chatflow").detail, "Conversation app");
  assert.equal(nodeDefinition("agent").shortDescription, "Inference");
  assert.equal(listSkills()[0].detail, "Returns time");
  assert.equal(listMCPServers()[0].tools[0].detail, "Returns text");
});
