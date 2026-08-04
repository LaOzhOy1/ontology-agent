// Build all 4 OntoAgent UX pages into a single .fig document,
// one OpenPencil Page per screen (maps to Figma's Page concept).
import { SceneGraph, IORegistry, BUILTIN_IO_FORMATS } from "@open-pencil/core";
import { buildPage1 } from "./page1-home.mjs";
import { buildPage2 } from "./page2-canvas.mjs";
import { buildPage3 } from "./page3-detail.mjs";
import { buildPage4 } from "./page4-logs.mjs";

const graph = new SceneGraph();

const defaultPage = graph.getPages()[0];
graph.updateNode(defaultPage.id, { name: "1. 首页(Agent 列表)" });
await buildPage1(graph, defaultPage);

const page2 = graph.addPage("2. 工作流画布(编排+调试)");
await buildPage2(graph, page2);

const page3 = graph.addPage("3. 已发布 Agent 详情(对话-API)");
await buildPage3(graph, page3);

const page4 = graph.addPage("4. 调用日志与监控");
await buildPage4(graph, page4);

const io = new IORegistry(BUILTIN_IO_FORMATS);
const out = await io.writeDocument("fig", graph);
await Bun.write("ontoagent-ux.fig", out.data);
console.log("Written ontoagent-ux.fig, bytes:", out.data.length);
