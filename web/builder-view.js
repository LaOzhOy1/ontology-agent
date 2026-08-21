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
    historyButton: document.querySelector("#builderHistoryButton"),
    history: document.querySelector("#builderHistory"),
    historyClose: document.querySelector("#builderHistoryClose"),
    historyList: document.querySelector("#builderHistoryList"),
    historyMore: document.querySelector("#builderHistoryMore"),
    newThread: document.querySelector("#builderNewThread"),
    loadOlder: document.querySelector("#builderLoadOlder"),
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
    messages: [],
    pendingResume: null,
    running: false,
    abortController: null,
    active: false,
    recoveryTimer: null,
    threads: [],
    nextCursor: "",
    nextBefore: "",
  };
  const entryTarget = new URLSearchParams(window.location.search).get("target");
  els.target.value = entryTarget || state.targetID;
  els.input.value = state.inputDraft;
  let messageSequence = 0;
  persistSession();

  els.back.addEventListener("click", onBack);
  els.historyButton.addEventListener("click", () => {
    els.history.hidden = !els.history.hidden;
  });
  els.historyClose.addEventListener("click", () => {
    els.history.hidden = true;
  });
  els.historyMore.addEventListener("click", () => void loadThreadList(true));
  els.newThread.addEventListener("click", startNewThread);
  els.loadOlder.addEventListener("click", () => void loadTurns(true));
  els.refresh.addEventListener("click", () => void refreshPreview());
  els.target.addEventListener("change", () => {
    if (state.targetID !== targetID()) {
      state.threadID = "";
      state.messages = [];
      state.pendingResume = null;
      renderMessages();
      renderThreadHistory();
    }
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
  els.input.addEventListener("input", () => {
    state.inputDraft = els.input.value;
    persistSession();
  });

  async function activate() {
    state.active = true;
    document.body.classList.add("builder-page");
    els.view.classList.add("active");
    renderMessages();
    syncComposer();
    await restoreThread();
    await loadAgentOptions();
    await refreshPreview();
    window.setTimeout(() => els.input.focus(), 0);
  }

  function deactivate() {
    state.active = false;
    document.body.classList.remove("builder-page");
    clearTimeout(state.recoveryTimer);
    els.history.hidden = true;
    els.view.classList.remove("active");
  }

  async function restoreThread() {
    try {
      await loadThreadList();
      let thread = null;
      if (state.threadID) {
        const result = await api.getBuilderThread(state.threadID);
        thread = result.thread;
        state.threads = uniqueThreads([thread, ...state.threads]);
      } else if (!entryTarget) {
        thread = state.threads[0] ?? null;
      }
      if (!thread) {
        updateSessionStatus();
        return;
      }
      await selectThread(thread);
    } catch {
      state.threadID = "";
      state.messages = [];
      state.pendingResume = null;
      renderMessages();
      updateSessionStatus();
      persistSession();
    }
  }

  async function loadThreadList(append = false) {
    const page = await api.listBuilderThreads({
      status: "active",
      cursor: append ? state.nextCursor : "",
      limit: 100,
    });
    state.threads = append
      ? uniqueThreads([...state.threads, ...(page.threads ?? [])])
      : uniqueThreads(page.threads ?? []);
    state.nextCursor = page.next_cursor || "";
    renderThreadHistory();
  }

  async function selectThread(thread) {
    clearTimeout(state.recoveryTimer);
    state.threadID = thread.thread_id;
    state.targetID = thread.target_agent_uid || thread.title || state.targetID;
    els.target.value = state.targetID;
    state.nextBefore = "";
    await loadTurns();
    renderThreadHistory();
    els.history.hidden = true;
    persistSession();
    await refreshPreview();
  }

  function startNewThread() {
    clearTimeout(state.recoveryTimer);
    state.threadID = "";
    state.messages = [];
    state.pendingResume = null;
    state.nextBefore = "";
    renderMessages();
    renderThreadHistory();
    updateSessionStatus();
    syncComposer();
    persistSession();
    els.history.hidden = true;
    els.input.focus();
  }

  async function archiveThread(threadID) {
    await api.archiveBuilderThread(threadID);
    state.threads = state.threads.filter((thread) => thread.thread_id !== threadID);
    if (state.threadID === threadID) {
      const next = state.threads[0];
      if (next) await selectThread(next);
      else startNewThread();
    }
    renderThreadHistory();
  }

  async function loadTurns(appendOlder = false) {
    if (!state.threadID) return;
    const previousHeight = els.messages.scrollHeight;
    const previousTop = els.messages.scrollTop;
    const page = await api.listBuilderTurns(state.threadID, {
      before: appendOlder ? state.nextBefore : "",
      limit: 100,
    });
    const loaded = [...(page.turns ?? [])].reverse().map(messageFromTurn);
    state.messages = appendOlder ? [...loaded, ...state.messages] : loaded;
    state.nextBefore = page.next_before || "";
    els.loadOlder.hidden = !state.nextBefore;
    messageSequence = state.messages.length;
    state.pendingResume = pendingResumeFromMessages(state.messages);
    renderMessages(!appendOlder);
    if (appendOlder) {
      els.messages.scrollTop = previousTop + (els.messages.scrollHeight - previousHeight);
    }
    updateSessionStatus();
    syncComposer();
    persistSession();
    if (state.messages.some((message) => message.status === "running")) scheduleRecovery();
  }

  function scheduleRecovery() {
    clearTimeout(state.recoveryTimer);
    if (!state.active || !state.threadID) return;
    state.recoveryTimer = window.setTimeout(async () => {
      try {
        await loadTurns();
        await loadThreadList();
      } catch {
        scheduleRecovery();
      }
    }, 2000);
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
    const target = await loadTargetDefinition(agentID);
    try {
      await ensureThread(agentID, target);
    } catch (error) {
      showToast(t("builder.failed", { error: error.message ?? String(error) }), "error");
      return;
    }
    appendMessage({ role: "user", text: input });
    const reply = appendMessage({ role: "assistant", text: "", think: "", todos: [], status: "running" });
    els.input.value = "";
    state.inputDraft = "";
    setRunning(true);
    try {
      state.abortController = new AbortController();
      const definition = target?.definition;
      const ontologyID = definition?.ontology_binding?.ontology_id ?? definition?.ontology_ref?.ontology_id ?? "";
      const response = await api.sendBuilderMessage(
        state.threadID,
        input,
        newClientRequestID(),
        ontologyID,
        { signal: state.abortController.signal },
      );
      await consumeBuilderStream(response, reply);
    } catch (error) {
      finishWithError(reply, error);
    } finally {
      state.abortController = null;
      setRunning(false);
      try {
        await loadTurns();
        await loadThreadList();
      } catch {
        updateMessage(reply);
        scheduleRecovery();
      }
      persistSession();
      if (reply.status === "completed") await refreshPreview();
      await loadAgentOptions();
    }
  }

  async function loadTargetDefinition(agentID) {
    try {
      return await api.getAgentDraft(agentID);
    } catch {
      return null;
    }
  }

  async function ensureThread(agentID, target) {
    if (state.threadID) return;
    const targetAgentID = target?.agent_uid || target?.definition ? agentID : "";
    const result = await api.createBuilderThread(targetAgentID, agentID);
    state.threadID = result.thread.thread_id;
    state.threads = uniqueThreads([result.thread, ...state.threads]);
    renderThreadHistory();
    updateSessionStatus();
    persistSession();
  }

  async function consumeBuilderStream(response, reply) {
    await consumeEventStream(response, (raw) => applyStreamEnvelope(reply, raw));
  }

  function applyStreamEnvelope(reply, envelope) {
    if (envelope.run_id) reply.runID = envelope.run_id;
    if (envelope.message_id) reply.persistedID = envelope.message_id;
    if (envelope.workflow_event) {
      applyEvent(reply, normalizeRunEvent(envelope.workflow_event));
      return;
    }
    switch (envelope.type) {
      case "run_completed":
        reply.status = "completed";
        reply.text = envelope.content || reply.text || t("builder.completed");
        state.pendingResume = null;
        break;
      case "run_waiting_human":
        reply.status = "waiting";
        state.pendingResume ??= {
          runID: envelope.run_id,
          replyID: reply.id,
          prompt: t("builder.confirmPrompt"),
          options: [],
        };
        break;
      case "run_failed":
        reply.status = "failed";
        reply.text = envelope.error_message || reply.text;
        break;
      case "run_interrupted":
        reply.status = "stopped";
        reply.text = envelope.error_message || reply.text || t("builder.interrupted");
        break;
    }
    updateMessage(reply);
    persistSession();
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
        runID: reply.runID || event.run_id,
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

  function renderMessages(scroll = true) {
    els.empty.hidden = state.messages.length > 0;
    for (const node of [...els.messages.children]) {
      if (node !== els.empty && node !== els.loadOlder) node.remove();
    }
    for (const message of state.messages) {
      appendMessageElement(message, false);
    }
    if (scroll) els.messages.scrollTop = els.messages.scrollHeight;
  }

  function renderThreadHistory() {
    els.historyList.innerHTML = "";
    for (const thread of state.threads) {
      const row = document.createElement("div");
      row.className = `builder-history-row${thread.thread_id === state.threadID ? " active" : ""}`;
      const select = document.createElement("button");
      select.type = "button";
      select.className = "builder-history-select";
      const title = document.createElement("strong");
      title.textContent = thread.title || thread.target_agent_uid || t("builder.newSession");
      const updated = document.createElement("small");
      updated.textContent = new Date(thread.updated_at).toLocaleString(currentLocale(), {
        month: "short", day: "numeric", hour: "2-digit", minute: "2-digit",
      });
      select.append(title, updated);
      select.addEventListener("click", () => void selectThread(thread));
      const archive = document.createElement("button");
      archive.type = "button";
      archive.className = "icon-button builder-history-archive";
      archive.setAttribute("aria-label", t("builder.archiveThread"));
      archive.title = t("builder.archiveThread");
      archive.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 7h14M8 7V5h8v2M7 7l1 12h8l1-12M10 11v5M14 11v5" /></svg>';
      archive.addEventListener("click", () => void archiveThread(thread.thread_id));
      row.append(select, archive);
      els.historyList.append(row);
    }
    els.historyMore.hidden = !state.nextCursor;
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
      const response = await api.resumeBuilderRun(
        state.threadID,
        runID,
        humanInput,
        option,
        { signal: state.abortController.signal },
      );
      await consumeBuilderStream(response, reply);
    } catch (error) {
      finishWithError(reply, error);
    } finally {
      state.abortController = null;
      setRunning(false);
      try {
        await loadTurns();
      } catch {
        updateMessage(reply);
        scheduleRecovery();
      }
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
    const backgroundActive = state.messages.some((message) => message.status === "running");
    els.send.disabled = waiting || (!state.running && backgroundActive);
    els.send.classList.toggle("is-running", state.running);
    els.send.classList.toggle("builder-stop", state.running);
    els.sendLabel.textContent = t(state.running ? "builder.stop" : "workflowRun.send");
    els.input.disabled = state.running || waiting || backgroundActive;
  }

  function persistSession() {
    state.targetID = targetID();
    state.inputDraft = els.input.value;
    try {
      localStorage.setItem(BUILDER_SESSION_STORAGE_KEY, JSON.stringify({
        version: 2,
        threadID: state.threadID,
        targetID: state.targetID,
        inputDraft: state.inputDraft,
        createdAt: state.createdAt,
      }));
    } catch {
      // Browser storage is optional; Builder Threads remain authoritative.
    }
  }

  function localeChanged() {
    updateSessionStatus();
    renderMessages();
    syncComposer();
    void refreshPreview();
  }

  function updateSessionStatus() {
    els.sessionStatus.textContent = state.threadID || t("builder.newSession");
  }

  return { activate, deactivate, refreshPreview, localeChanged };
}

function messageFromTurn(turn) {
  const metadata = turn.metadata && typeof turn.metadata === "object" ? turn.metadata : {};
  const waiting = turn.role === "assistant" && turn.status === "streaming" && metadata.waiting_human;
  return {
    id: turn.turn_id,
    persistedID: turn.turn_id,
    runID: turn.run_id ?? "",
    role: turn.role === "user" ? "user" : "assistant",
    text: String(turn.content ?? ""),
    think: String(metadata.think ?? ""),
    todos: Array.isArray(metadata.todos) ? metadata.todos : [],
    waitingOutput: waiting ? metadata.waiting_human : null,
    status: waiting ? "waiting" : builderMessageStatus(turn.status),
    createdAt: Date.parse(turn.created_at) || Date.now(),
  };
}

function builderMessageStatus(status) {
  switch (status) {
    case "streaming":
    case "pending":
      return "running";
    case "failed":
      return "failed";
    case "interrupted":
      return "stopped";
    default:
      return "completed";
  }
}

function pendingResumeFromMessages(messages) {
  const reply = [...messages].reverse().find((message) => message.status === "waiting" && message.runID);
  if (!reply) return null;
  const output = reply.waitingOutput && typeof reply.waitingOutput === "object" ? reply.waitingOutput : {};
  return {
    runID: reply.runID,
    replyID: reply.id,
    prompt: String(output.human_prompt ?? ""),
    options: Array.isArray(output.options) ? output.options : [],
  };
}

function uniqueThreads(threads) {
  const seen = new Set();
  return threads.filter((thread) => {
    if (!thread?.thread_id || seen.has(thread.thread_id)) return false;
    seen.add(thread.thread_id);
    return true;
  });
}

function newClientRequestID() {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID();
  return `builder-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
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
