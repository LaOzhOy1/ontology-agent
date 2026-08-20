import { consumeEventStream } from "./api.js";
import { BUILDER_SESSION_STORAGE_KEY, createBuilderSession, normalizeBuilderSession } from "./builder-session.js";
import { normalizeRunEvent } from "./run-events.js";
import { isPinnedToBottom, workflowReplyText } from "./workflow-debug-chat.js";
import { layeredLayout } from "./workflow-state.js";
import { buildTodoPanel } from "./todo-panel.js";
import { currentLocale, t } from "./i18n.js";

export function createBuilderView({ api, onBack, onOpenEditor, showToast }) {
  const els = {
    view: document.querySelector("#builderView"),
    back: document.querySelector("#builderBackButton"),
    target: document.querySelector("#builderTargetAgent"),
    options: document.querySelector("#builderAgentOptions"),
    refresh: document.querySelector("#builderRefreshPreview"),
    openEditor: document.querySelector("#builderOpenEditor"),
    messages: document.querySelector("#builderMessages"),
    empty: document.querySelector("#builderEmpty"),
    form: document.querySelector("#builderForm"),
    input: document.querySelector("#builderInput"),
    send: document.querySelector("#builderSend"),
    sendLabel: document.querySelector("#builderSendLabel"),
    preview: document.querySelector("#builderPreview"),
    previewTitle: document.querySelector("#builderPreviewTitle"),
    previewStatus: document.querySelector("#builderPreviewStatus"),
    sessionStatus: document.querySelector("#builderSessionStatus"),
  };
  const restored = loadBuilderSession();
  const state = {
    ...(restored ?? createBuilderSession()),
    running: false,
    abortController: null,
  };
  const entryTarget = new URLSearchParams(window.location.search).get("target");
  els.target.value = entryTarget || state.targetID;
  let messageSequence = state.messages.length;
  for (const message of state.messages) {
    if (message.status === "running") {
      message.status = "stopped";
      message.text = message.text || t("builder.interrupted");
    }
  }
  persistSession();

  els.back.addEventListener("click", onBack);
  els.refresh.addEventListener("click", () => void refreshPreview());
  els.target.addEventListener("change", () => {
    state.targetID = targetID();
    persistSession();
    void refreshPreview();
  });
  els.openEditor.addEventListener("click", () => {
    const id = targetID();
    if (id) onOpenEditor(id);
  });
  els.form.addEventListener("submit", (event) => {
    event.preventDefault();
    if (state.running) {
      stop();
      return;
    }
    void send();
  });
  els.input.addEventListener("keydown", (event) => {
    if (event.key !== "Enter" || event.shiftKey || event.isComposing) return;
    event.preventDefault();
    els.form.requestSubmit();
  });

  async function activate() {
    els.view.classList.add("active");
    els.sessionStatus.textContent = state.sessionID;
    renderMessages();
    syncComposer();
    await loadAgentOptions();
    await refreshPreview();
    window.setTimeout(() => els.input.focus(), 0);
  }

  function deactivate() {
    els.view.classList.remove("active");
  }

  async function loadAgentOptions() {
    try {
      const data = await api.listAgents();
      els.options.innerHTML = "";
      for (const agent of data.agents ?? []) {
        const option = document.createElement("option");
        option.value = agent.agent_id;
        els.options.append(option);
      }
    } catch {
      els.options.innerHTML = "";
    }
  }

  async function send() {
    const input = els.input.value.trim();
    const agentID = targetID();
    if (!input || !agentID || state.running || state.pendingResume) return;
    appendMessage({ role: "user", text: input });
    const reply = appendMessage({ role: "assistant", text: "", think: "", todos: [], status: "running" });
    els.input.value = "";
    setRunning(true);
    const request = `目标 Agent ID：${agentID}\n\n用户需求：${input}`;
    try {
      state.abortController = new AbortController();
      const response = await api.streamRun("agent-builder", "", request, state.sessionID, null, {
        signal: state.abortController.signal,
      });
      await consumeBuilderStream(response, reply);
    } catch (error) {
      finishWithError(reply, error);
    } finally {
      state.abortController = null;
      setRunning(false);
      updateMessage(reply);
      persistSession();
      if (reply.status === "completed") await refreshPreview();
      await loadAgentOptions();
    }
  }

  async function consumeBuilderStream(response, reply) {
    await consumeEventStream(response, (raw) => applyEvent(reply, normalizeRunEvent(raw)));
    if (reply.status === "running") {
      reply.status = "completed";
      if (!reply.text) reply.text = t("builder.completed");
    }
  }

  function applyEvent(reply, event) {
    if (event.run_id && event.run_id !== "backend-run") reply.runID = event.run_id;
    if (event.node_id === "builder_agent") {
      if (event.type === "text_delta") reply.text += event.delta;
      if (event.type === "text_reset") reply.text = "";
      if (event.type === "think_delta") reply.think += event.delta;
      if (event.type === "todo_update") reply.todos = event.todos ?? [];
      if (event.status === "failed") {
        reply.status = "failed";
        reply.text = event.error || reply.text;
      }
    }
    if (event.status === "waiting_human") {
      state.pendingResume = {
        runID: event.run_id,
        replyID: reply.id,
        prompt: extractHumanPrompt(event),
        options: extractHumanOptions(event),
      };
      reply.status = "waiting";
    }
    if ((event.node_type === "end" || event.node_id === "end") && event.status === "success") {
      const finalText = workflowReplyText(event.output_json);
      if (finalText) reply.text = finalText;
      reply.status = "completed";
      state.pendingResume = null;
    }
    updateMessage(reply);
    persistSession();
  }

  function appendMessage(message) {
    messageSequence += 1;
    const record = {
      id: `builder-message-${messageSequence}`,
      createdAt: Date.now(),
      status: "completed",
      ...message,
    };
    state.messages.push(record);
    appendMessageElement(record);
    persistSession();
    return record;
  }

  function renderMessages() {
    els.empty.hidden = state.messages.length > 0;
    for (const node of [...els.messages.children]) {
      if (node !== els.empty) node.remove();
    }
    for (const message of state.messages) {
      appendMessageElement(message, false);
    }
    els.messages.scrollTop = els.messages.scrollHeight;
  }

  function appendMessageElement(message, scroll = true) {
    els.empty.hidden = true;
    const article = document.createElement("article");
    article.dataset.messageId = message.id;
    els.messages.append(article);
    renderMessageElement(article, message);
    if (scroll) els.messages.scrollTop = els.messages.scrollHeight;
  }

  function updateMessage(message) {
    const article = els.messages.querySelector(`[data-message-id="${CSS.escape(message.id)}"]`);
    if (!article) {
      appendMessageElement(message);
      return;
    }
    const follow = isPinnedToBottom(els.messages.scrollTop, els.messages.clientHeight, els.messages.scrollHeight);
    renderMessageElement(article, message);
    if (follow) els.messages.scrollTop = els.messages.scrollHeight;
  }

  function renderMessageElement(article, message) {
    article.className = `workflow-chat-message ${message.role} ${message.status}`;
    const header = document.createElement("div");
    header.className = "workflow-chat-message-header";
    const identity = document.createElement("span");
    identity.className = "workflow-chat-identity";
    identity.textContent = t(message.role === "user" ? "builder.you" : "builder.assistant");
    const time = document.createElement("time");
    time.textContent = new Date(message.createdAt).toLocaleTimeString(currentLocale(), { hour: "2-digit", minute: "2-digit" });
    header.append(identity, time);

    const bubble = document.createElement("div");
    bubble.className = "workflow-chat-bubble";
    const content = document.createElement("div");
    content.className = "workflow-chat-content";
    const text = message.text || (message.status === "running" ? t("builder.planning") : "");
    if (message.role === "assistant" && message.status !== "running") {
      content.append(renderBuilderMarkdown(text));
    } else {
      content.textContent = text;
    }
    bubble.append(content);
    if (message.think) bubble.append(thinkPanel(message.think, message.status === "running"));
    if (message.todos?.length) bubble.append(buildTodoPanel(message.todos, todoLabels()));
    article.replaceChildren(header, bubble);
    if (message.status === "waiting" && state.pendingResume?.replyID === message.id) {
      article.append(renderResumeControls(message));
    }
  }

  function todoLabels() {
    return {
      title: t("builder.taskProgress"),
      progress: ({ done, total }) => `${done}/${total}`,
      statusLabel: (status) => t(`todo.status.${status}`),
    };
  }

  function thinkPanel(text, streaming) {
    const details = document.createElement("details");
    details.className = "workflow-chat-think";
    const summary = document.createElement("summary");
    summary.textContent = t(streaming ? "builder.thinking" : "workflowRun.thinkLabel");
    const body = document.createElement("div");
    body.className = "workflow-chat-think-body";
    body.textContent = text;
    details.append(summary, body);
    return details;
  }

  function renderResumeControls(reply) {
    const form = document.createElement("form");
    form.className = "builder-resume-form";
    const prompt = document.createElement("p");
    prompt.className = "builder-resume-prompt";
    prompt.textContent = state.pendingResume.prompt || t("builder.confirmPrompt");
    const input = document.createElement("textarea");
    input.rows = 2;
    input.className = "builder-resume-input";
    input.value = t("builder.approvedInput");
    input.placeholder = t("builder.resumePlaceholder");
    const actions = document.createElement("div");
    actions.className = "builder-resume-actions";
    for (const option of state.pendingResume.options ?? []) {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "button secondary compact-button";
      button.textContent = option.label ?? option.id;
      button.addEventListener("click", () => void resume(reply, input.value, option));
      actions.append(button);
    }
    const submit = document.createElement("button");
    submit.type = "submit";
    submit.className = "button primary compact-button";
    submit.textContent = t("builder.continue");
    actions.append(submit);
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      void resume(reply, input.value);
    });
    form.append(prompt, input, actions);
    return form;
  }

  async function resume(reply, humanInput, option) {
    if (state.running || !state.pendingResume?.runID) return;
    const runID = state.pendingResume.runID;
    state.pendingResume = null;
    reply.status = "running";
    updateMessage(reply);
    setRunning(true);
    try {
      state.abortController = new AbortController();
      const response = await api.resumeRun(runID, humanInput, option, { signal: state.abortController.signal });
      await consumeBuilderStream(response, reply);
    } catch (error) {
      finishWithError(reply, error);
    } finally {
      state.abortController = null;
      setRunning(false);
      updateMessage(reply);
      persistSession();
      if (reply.status === "completed") await refreshPreview();
      await loadAgentOptions();
    }
  }

  function stop() {
    state.abortController?.abort();
  }

  function finishWithError(reply, error) {
    if (error?.name === "AbortError") {
      reply.status = "stopped";
      reply.text = t("builder.stopped");
      return;
    }
    reply.status = "failed";
    reply.text = error.message ?? String(error);
    showToast(t("builder.failed", { error: reply.text }), "error");
  }

  function extractHumanPrompt(event) {
    const output = event.output_json ?? event.raw?.output ?? event.output;
    return output && typeof output === "object" && output.human_prompt
      ? String(output.human_prompt)
      : t("builder.confirmPrompt");
  }

  function extractHumanOptions(event) {
    const output = event.output_json ?? event.raw?.output ?? event.output;
    return output && typeof output === "object" && Array.isArray(output.options) ? output.options : [];
  }

  async function refreshPreview() {
    const agentID = targetID();
    els.previewTitle.textContent = agentID || t("builder.unspecified");
    if (!agentID) return;
    els.previewStatus.textContent = t("common.loading");
    try {
      const data = await api.getAgentDraft(agentID);
      renderPreview(data.definition);
      els.previewStatus.textContent = t("builder.draftSynced");
      els.previewStatus.className = "draft-state saved";
    } catch {
      els.preview.innerHTML = "";
      const empty = document.createElement("div");
      empty.className = "builder-preview-empty";
      empty.textContent = t("builder.draftMissing");
      els.preview.append(empty);
      els.previewStatus.textContent = t("builder.waitingCreate");
      els.previewStatus.className = "draft-state";
    }
  }

  function renderPreview(definition) {
    const nodes = definition?.nodes ?? [];
    const edges = (definition?.edges ?? []).map((edge, index) => ({
      id: `builder-edge-${index}`,
      source: edge.from,
      target: edge.to,
    }));
    const fallback = layeredLayout(nodes, edges);
    const positions = Object.fromEntries(nodes.map((node) => [
      node.id,
      { x: node.position?.x ?? fallback[node.id]?.x ?? 80, y: node.position?.y ?? fallback[node.id]?.y ?? 100 },
    ]));
    const width = Math.max(760, ...nodes.map((node) => positions[node.id].x + 260));
    const height = Math.max(460, ...nodes.map((node) => positions[node.id].y + 150));
    els.preview.innerHTML = "";
    const stage = document.createElement("div");
    stage.className = "builder-preview-stage";
    stage.style.width = `${width}px`;
    stage.style.height = `${height}px`;
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.classList.add("builder-preview-edges");
    svg.setAttribute("width", width);
    svg.setAttribute("height", height);
    for (const edge of edges) {
      const from = positions[edge.source];
      const to = positions[edge.target];
      if (!from || !to) continue;
      const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
      const x1 = from.x + 208;
      const y1 = from.y + 46;
      const x2 = to.x;
      const y2 = to.y + 46;
      const bend = Math.max(70, Math.abs(x2 - x1) * 0.45);
      path.setAttribute("d", `M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 - bend} ${y2}, ${x2} ${y2}`);
      svg.append(path);
    }
    stage.append(svg);
    for (const node of nodes) {
      const element = document.createElement("div");
      element.className = `workflow-node ${node.type} idle builder-preview-node`;
      element.style.transform = `translate(${positions[node.id].x}px, ${positions[node.id].y}px)`;
      element.innerHTML = `<div class="node-title"><span class="node-name"></span><span class="node-type"></span></div><div class="node-detail"></div><div class="node-status"><span class="status-pill"></span><span></span></div>`;
      element.querySelector(".node-name").textContent = node.id;
      element.querySelector(".node-type").textContent = nodeTypeLabel(node.type);
      element.querySelector(".node-detail").textContent = nodeDetail(node);
      element.querySelector(".node-status span:last-child").textContent = t("space.draft");
      stage.append(element);
    }
    els.preview.append(stage);
    requestAnimationFrame(() => fitPreview(stage, width, height));
  }

  function fitPreview(stage, width, height) {
    const scale = Math.min(1, (els.preview.clientWidth - 48) / width, (els.preview.clientHeight - 48) / height);
    stage.style.transform = `translate(24px, 24px) scale(${Math.max(0.35, scale)})`;
  }

  function targetID() {
    return els.target.value.trim();
  }

  function setRunning(running) {
    state.running = running;
    syncComposer();
  }

  function syncComposer() {
    const waiting = Boolean(state.pendingResume);
    els.send.disabled = waiting;
    els.send.classList.toggle("is-running", state.running);
    els.send.classList.toggle("builder-stop", state.running);
    els.sendLabel.textContent = t(state.running ? "builder.stop" : "workflowRun.send");
    els.input.disabled = state.running || waiting;
  }

  function persistSession() {
    state.targetID = targetID();
    try {
      localStorage.setItem(BUILDER_SESSION_STORAGE_KEY, JSON.stringify({
        version: 1,
        sessionID: state.sessionID,
        targetID: state.targetID,
        messages: state.messages,
        pendingResume: state.pendingResume,
      }));
    } catch {
      // Browser storage is optional; backend session memory remains authoritative.
    }
  }

  function localeChanged() {
    els.sessionStatus.textContent = state.sessionID;
    renderMessages();
    syncComposer();
    void refreshPreview();
  }

  return { activate, deactivate, refreshPreview, localeChanged };
}

function loadBuilderSession() {
  try {
    return normalizeBuilderSession(JSON.parse(localStorage.getItem(BUILDER_SESSION_STORAGE_KEY) || "null"));
  } catch {
    return null;
  }
}

function renderBuilderMarkdown(value) {
  const fragment = document.createDocumentFragment();
  const lines = String(value ?? "").trim().split(/\r?\n/);
  let index = 0;
  while (index < lines.length) {
    const line = lines[index];
    if (!line.trim()) {
      index += 1;
      continue;
    }
    if (line.trim().startsWith("```")) {
      const code = [];
      index += 1;
      while (index < lines.length && !lines[index].trim().startsWith("```")) {
        code.push(lines[index]);
        index += 1;
      }
      index += 1;
      const pre = document.createElement("pre");
      const element = document.createElement("code");
      element.textContent = code.join("\n");
      pre.append(element);
      fragment.append(pre);
      continue;
    }
    const heading = line.match(/^(#{1,3})\s+(.+)$/);
    if (heading) {
      const element = document.createElement(heading[1].length === 1 ? "h3" : "h4");
      element.append(renderBuilderInline(heading[2]));
      fragment.append(element);
      index += 1;
      continue;
    }
    const listMatch = line.match(/^\s*(-|\d+\.)\s+(.+)$/);
    if (listMatch) {
      const ordered = /\d+\./.test(listMatch[1]);
      const list = document.createElement(ordered ? "ol" : "ul");
      while (index < lines.length) {
        const item = lines[index].match(/^\s*(-|\d+\.)\s+(.+)$/);
        if (!item || /\d+\./.test(item[1]) !== ordered) break;
        const element = document.createElement("li");
        element.append(renderBuilderInline(item[2]));
        list.append(element);
        index += 1;
      }
      fragment.append(list);
      continue;
    }
    const paragraph = [];
    while (index < lines.length && lines[index].trim() && !/^(#{1,3})\s+/.test(lines[index]) && !/^\s*(-|\d+\.)\s+/.test(lines[index]) && !lines[index].trim().startsWith("```")) {
      paragraph.push(lines[index].trim());
      index += 1;
    }
    const element = document.createElement("p");
    element.append(renderBuilderInline(paragraph.join(" ")));
    fragment.append(element);
  }
  return fragment;
}

function renderBuilderInline(value) {
  const fragment = document.createDocumentFragment();
  const text = String(value ?? "");
  const pattern = /(\*\*[^*]+\*\*|`[^`]+`)/g;
  let cursor = 0;
  for (const match of text.matchAll(pattern)) {
    if (match.index > cursor) fragment.append(document.createTextNode(text.slice(cursor, match.index)));
    const token = match[0];
    const element = document.createElement(token.startsWith("**") ? "strong" : "code");
    element.textContent = token.startsWith("**") ? token.slice(2, -2) : token.slice(1, -1);
    fragment.append(element);
    cursor = match.index + token.length;
  }
  if (cursor < text.length) fragment.append(document.createTextNode(text.slice(cursor)));
  return fragment;
}

function nodeTypeLabel(type) {
  const key = ({
    trigger: "builder.node.trigger",
    agent: "builder.node.agent",
    tool: "builder.node.tool",
    code: "builder.node.code",
    if_else: "builder.node.ifElse",
    variable_aggregator: "builder.node.aggregator",
    assigner: "builder.node.assigner",
    parameter_extractor: "builder.node.extractor",
    end: "builder.node.end",
  })[type];
  return key ? t(key) : type;
}

function nodeDetail(node) {
  if (node.type === "agent") return node.agent_config?.model_id ?? t("builder.modelInference");
  if (node.type === "tool") return node.tool_config?.tool_name ?? t("builder.toolCall");
  if (node.type === "end") return t("builder.outputCount", { count: node.end_config?.outputs?.length ?? 0 });
  return nodeTypeLabel(node.type);
}
