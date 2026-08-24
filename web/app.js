import { consumeEventStream, createAPI } from "./api.js";
import {
  defaultModelID,
  defaultProviderID,
  listModelProviders,
  modelSelectionNeedsReconciliation,
  modelIDs,
  providerFields,
  reconcileAgentModelConfig,
  setModelProviders,
  SYSTEM_PROMPT_FIELD,
} from "./model-providers.js";
import { applyNodeTextDelta, applyNodeThinkDelta, applyNodeTodoSnapshot, normalizeRunEvent, normalizeStatus, resetNodeTextStream } from "./run-events.js";
import { renderIfElseEditor } from "./if-else-editor.js";
import {
  countCompletedWorkflowNodes,
  findChatDisplaySource,
  findStreamingReplyNode,
  findWorkflowEndOutput,
  isPinnedToBottom,
  workflowReplyText,
} from "./workflow-debug-chat.js";
import { demoModeEnabled, successfulBackendRun } from "./run-policy.js";
import { currentLocale, setLocale, supportedLocales, t, translatePage } from "./i18n.js";
import { readOntologyFilePair, TTLFileError } from "./ontology-files.js";
import {
  applicationType,
  hasUICatalog,
  listCatalogLocales,
  listMCPServers,
  listSkills,
  nodeDefinition,
  setUICatalog,
} from "./ui-catalog.js";
import {
  contentHash,
  draftPayload,
  layeredLayout,
  normalizeChatVariables,
  normalizeNodeConfig,
  normalizeState,
} from "./workflow-state.js";
import { formatSelector, insertPlaceholderAtCursor, nodeOutputSuggestions, variableSuggestions } from "./variable-selectors.js";
import { renderVariableInserter, renderVariablePicker, renderVariablePool } from "./variable-picker.js";
import { removeNodeFromWorkflow } from "./workflow-node-actions.js";
import { buildTodoPanel } from "./todo-panel.js";
import {
  MAX_ZOOM,
  MIN_ZOOM,
  ZOOM_STEPS,
  fitViewport,
  nextZoomStep,
  normalizeViewport,
  screenToFlow,
  zoomAtPoint,
} from "./canvas-viewport.js";
import { bezierPath, hitTestEdge, portPoint, sourceHandles, validateConnection } from "./workflow-connections.js";
import {
  GROUP_DEFAULT_HEIGHT,
  GROUP_DEFAULT_WIDTH,
  clampGroupSize,
  normalizeGroups,
} from "./workflow-groups.js";
import { nodeConfigurationIssues, validateWorkflow } from "./workflow-validation.js";
import { createRunLogsView } from "./run-logs-view.js";
import { createOntologyView } from "./rule-config.js";
import { createOntologyBindingPanel, normalizeOntologyBinding } from "./ontology-binding.js";
import { createAutoSaveController } from "./auto-save.js";
import { detectRuntimeBasePath, isDeployedMode } from "./base-path.js";
import { createBuilderView } from "./builder-view.js";
import { buildBuilderRunInput } from "./builder-input.js";
import {
  CHAT_SESSION_STORAGE_KEY,
  applyChatStreamEnvelope,
  createChatSession,
  messageFromChatRecord,
  newChatRequestID,
  normalizeChatSession,
  pendingResumeFromChatMessages,
} from "./chat-session.js";
import {
  createRequirementSession,
  normalizeRequirementSession,
  requirementSessionExpired,
  requirementSessionLocksEditor,
} from "./requirement-session.js";

const NODE_DEFS = Object.fromEntries(
  // Keep the legacy For definition only so old drafts can render and be deleted;
  // it is deliberately absent from the palette and rejected by validation.
  ["trigger", "agent", "tool", "code", "if_else", "for", "variable_aggregator", "assigner", "parameter_extractor", "end"].map((type) => [
    type,
    {
      type,
      get label() {
        return nodeDefinition(type).label;
      },
      get defaultName() {
        return nodeDefinition(type).defaultName;
      },
      get detail() {
        return nodeDefinition(type).detail;
      },
      get shortDescription() {
        return nodeDefinition(type).shortDescription;
      },
    },
  ]),
);

const WORKFLOW_NODE_WIDTH = 208;
const WORKFLOW_NODE_HEIGHT = 92;
const AUTO_SAVE_DELAY_MS = 800;
const REQUIREMENT_STORAGE_KEY = "ontoagent.requirement.session";

const BASE_PATH = detectRuntimeBasePath();
const DEPLOYED_MODE = isDeployedMode(BASE_PATH);
const LOCAL_HOST = ["localhost", "127.0.0.1"].includes(window.location.hostname);
// Behind the AlitaSense Manager gateway every request stays same-origin under
// the app base path; the gateway injects the user JWT, so no API key is sent.
const DEFAULT_API_BASE = DEPLOYED_MODE
  ? `${window.location.origin}${BASE_PATH.slice(0, -1)}`
  : LOCAL_HOST
    ? "http://127.0.0.1:8080"
    : `${window.location.origin}/api`;
const API_BASE = localStorage.getItem("ontoagent.api.base") || DEFAULT_API_BASE;
const API_KEY = localStorage.getItem("ontoagent.api.key") || "dev-api-key";
const DEMO_MODE = demoModeEnabled(localStorage);
const api = createAPI(API_BASE, API_KEY, { deployed: DEPLOYED_MODE });
const ENTRY_PARAMS = new URLSearchParams(window.location.search);
const ENTRY_AGENT_ID = ENTRY_PARAMS.get("agent_id") || ENTRY_PARAMS.get("agentId") || "";
const ENTRY_VIEW = ENTRY_PARAMS.get("view") || "";
const ENTRY_SOURCE = ENTRY_PARAMS.get("source") || "";
const ENTRY_MODE = ENTRY_PARAMS.get("mode") || "";
const ALITA_AGENT_ENTRY = ENTRY_SOURCE === "alita-agent";

let modelProviderStatus = {};

const initialState = {
  agentId: "default-data-query-agent",
  agentName: "默认问数 Agent",
  sessionId: "session-a",
  debugInput: "hello",
  failureStrategy: "fail_fast",
  semanticBundleRef: null,
  ontologyRef: null,
  ontologyBinding: null,
  fundaryPipeline: null,
  ontologyFile: null,
  mappingFile: null,
  chatVariables: [],
  viewport: { x: 0, y: 0, zoom: 1 },
  nodes: [
    {
      id: "trigger",
      type: "trigger",
      name: NODE_DEFS.trigger.defaultName,
      x: 90,
      y: 138,
      status: "idle",
      config: {},
    },
    {
      id: "agent",
      type: "agent",
      name: NODE_DEFS.agent.defaultName,
      x: 365,
      y: 138,
      status: "idle",
      config: {
        provider: "deepseek",
        model_id: "",
        system_prompt: "你是问数 Agent。使用绑定的本体和映射理解问题，并只依据工具返回的真实数据回答。",
        temperature: 0.2,
        skill_ids: ["ontology_sparql_generation"],
        mcp_server_ids: [],
        hitl: false,
      },
    },
    {
      id: "end",
      type: "end",
      name: NODE_DEFS.end.defaultName,
      x: 640,
      y: 138,
      status: "idle",
      config: {},
    },
  ],
  edges: [
    { id: "edge-1", source: "trigger", target: "agent" },
    { id: "edge-2", source: "agent", target: "end" },
  ],
  groups: [],
  saveHistory: [],
  timeline: [],
};

const els = {
  spaceView: document.querySelector("#spaceView"),
  builderView: document.querySelector("#builderView"),
  logsView: document.querySelector("#logsView"),
  ontologyView: document.querySelector("#ontologyView"),
  editorView: document.querySelector("#editorView"),
  agentList: document.querySelector("#agentList"),
  agentCountLabel: document.querySelector("#agentCountLabel"),
  agentSearch: document.querySelector("#agentSearch"),
  newAgentButton: document.querySelector("#newAgentButton"),
  openBuilderButton: document.querySelector("#openBuilderButton"),
  openRunLogsButton: document.querySelector("#openRunLogsButton"),
  openOntologyButton: document.querySelector("#openOntologyButton"),
  statusFilter: document.querySelector("#statusFilter"),
  sortFilter: document.querySelector("#sortFilter"),
  createDialog: document.querySelector("#createDialog"),
  closeCreateDialog: document.querySelector("#closeCreateDialog"),
  ontologySelect: document.querySelector("#ontologySelect"),
  ontologyFileInput: document.querySelector("#ontologyFileInput"),
  mappingFileInput: document.querySelector("#mappingFileInput"),
  dslFileInput: document.querySelector("#dslFileInput"),
  toast: document.querySelector("#toast"),
  backButton: document.querySelector("#backButton"),
  agentName: document.querySelector("#agentName"),
  draftState: document.querySelector("#draftState"),
  saveDraftButton: document.querySelector("#saveDraftButton"),
  runDebugButton: document.querySelector("#runDebugButton"),
  runDebugButtonLabel: document.querySelector("#runDebugButtonLabel"),
  publishButton: document.querySelector("#publishButton"),
  agentIdInput: document.querySelector("#agentIdInput"),
  sessionIdInput: document.querySelector("#sessionIdInput"),
  editorLockStatus: document.querySelector("#editorLockStatus"),
  editorLockSurfaces: [...document.querySelectorAll("[data-editor-lock-surface]")],
  debugInput: document.querySelector("#debugInput"),
  canvas: document.querySelector("#canvas"),
  canvasViewport: document.querySelector("#canvasViewport"),
  groupLayer: document.querySelector("#groupLayer"),
  nodeLayer: document.querySelector("#nodeLayer"),
  edgeLayer: document.querySelector("#edgeLayer"),
  zoomOutButton: document.querySelector("#zoomOutButton"),
  zoomInButton: document.querySelector("#zoomInButton"),
  zoomSelect: document.querySelector("#zoomSelect"),
  fitViewButton: document.querySelector("#fitViewButton"),
  autoLayoutButton: document.querySelector("#autoLayoutButton"),
  addGroupButton: document.querySelector("#addGroupButton"),
  validationButton: document.querySelector("#validationButton"),
  ontologyBindingButton: document.querySelector("#ontologyBindingButton"),
  ontologyBindingLabel: document.querySelector("#ontologyBindingLabel"),
  validationButtonLabel: document.querySelector("#validationButtonLabel"),
  validationCount: document.querySelector("#validationCount"),
  validationPanel: document.querySelector("#validationPanel"),
  variablePoolButton: document.querySelector("#variablePoolButton"),
  variablePoolPanel: document.querySelector("#variablePoolPanel"),
  variablePoolContent: document.querySelector("#variablePoolContent"),
  closeVariablePool: document.querySelector("#closeVariablePool"),
  validationPanelCount: document.querySelector("#validationPanelCount"),
  validationPanelSummary: document.querySelector("#validationPanelSummary"),
  validationIssueList: document.querySelector("#validationIssueList"),
  closeValidationPanel: document.querySelector("#closeValidationPanel"),
  configContent: document.querySelector("#configContent"),
  nodeRunContent: document.querySelector("#nodeRunContent"),
  nodePanelTabs: document.querySelector("#nodePanelTabs"),
  nodeSettingsTab: document.querySelector("#nodeSettingsTab"),
  nodeLastRunTab: document.querySelector("#nodeLastRunTab"),
  nodeRunStatusDot: document.querySelector("#nodeRunStatusDot"),
  nodeRunButton: document.querySelector("#nodeRunButton"),
  nodeRunButtonLabel: document.querySelector("#nodeRunButtonLabel"),
  configPanelKicker: document.querySelector("#configPanelKicker"),
  configPanelTitle: document.querySelector("#configPanelTitle"),
  configSubtitle: document.querySelector("#configSubtitle"),
  selectedHint: document.querySelector("#selectedHint"),
  nodeCount: document.querySelector("#nodeCount"),
  saveCount: document.querySelector("#saveCount"),
  timeline: document.querySelector("#timeline"),
  runSummary: document.querySelector("#runSummary"),
  configTab: document.querySelector("#configTab"),
  debugTab: document.querySelector("#debugTab"),
  configPanel: document.querySelector("#configPanel"),
  debugPanel: document.querySelector("#debugPanel"),
  workflowRunDialog: document.querySelector("#workflowRunDialog"),
  workflowRunDialogTitle: document.querySelector("#workflowRunDialogTitle"),
  workflowRunForm: document.querySelector("#workflowRunForm"),
  workflowSendMode: document.querySelector("#workflowSendMode"),
  workflowSendModeButtons: document.querySelectorAll("[data-workflow-send-mode]"),
  closeWorkflowRunDialog: document.querySelector("#closeWorkflowRunDialog"),
  cancelWorkflowRun: document.querySelector("#cancelWorkflowRun"),
  maximizeWorkflowRunDialog: document.querySelector("#maximizeWorkflowRunDialog"),
  startWorkflowRun: document.querySelector("#startWorkflowRun"),
  workflowRunSendLabel: document.querySelector("#workflowRunSendLabel"),
  workflowRunInputHint: document.querySelector("#workflowRunInputHint"),
  workflowRunAgentMeta: document.querySelector("#workflowRunAgentMeta"),
  workflowRunSessionMeta: document.querySelector("#workflowRunSessionMeta"),
  publishedChatHistoryButton: document.querySelector("#publishedChatHistoryButton"),
  publishedChatHistory: document.querySelector("#publishedChatHistory"),
  publishedChatHistoryClose: document.querySelector("#publishedChatHistoryClose"),
  publishedChatHistoryList: document.querySelector("#publishedChatHistoryList"),
  publishedChatHistoryMore: document.querySelector("#publishedChatHistoryMore"),
  publishedChatNewButton: document.querySelector("#publishedChatNewButton"),
  publishedChatLoadOlder: document.querySelector("#publishedChatLoadOlder"),
  workflowChatEmpty: document.querySelector("#workflowChatEmpty"),
  workflowChatEmptyTitle: document.querySelector("#workflowChatEmpty strong"),
  workflowChatEmptyDescription: document.querySelector("#workflowChatEmpty p"),
  workflowChatMessages: document.querySelector("#workflowChatMessages"),
  nodeRunDialog: document.querySelector("#nodeRunDialog"),
  nodeRunForm: document.querySelector("#nodeRunForm"),
  closeNodeRunDialog: document.querySelector("#closeNodeRunDialog"),
  cancelNodeRun: document.querySelector("#cancelNodeRun"),
  startNodeRun: document.querySelector("#startNodeRun"),
  nodeRunDialogSubtitle: document.querySelector("#nodeRunDialogSubtitle"),
  nodeRunScopeName: document.querySelector("#nodeRunScopeName"),
  nodeRunScopeType: document.querySelector("#nodeRunScopeType"),
  nodeDebugInput: document.querySelector("#nodeDebugInput"),
  nodeDebugInputField: document.querySelector("#nodeDebugInputField"),
  nodeRunVariables: document.querySelector("#nodeRunVariables"),
  nodeRunVariableList: document.querySelector("#nodeRunVariableList"),
  languageSwitchers: document.querySelectorAll(".language-switcher"),
};

const storedDraft = loadStoredDraft();
const state = storedDraft?.payload
  ? { ...structuredClone(initialState), ...storedDraft.payload, timeline: [] }
  : structuredClone(initialState);
normalizeState(state);

let selectedNodeId = state.nodes[1]?.id ?? null;
let selectedEdgeId = null;
let selectedGroupId = null;
let validationResult = validateWorkflow(state, { modelProviders: listModelProviders() });
let validationPanelOpen = false;
let variablePoolOpen = false;
let hasSuccessfulWorkflowRun = false;
let lastSyncedHash = storedDraft?.syncedHash
  ?? (storedDraft?.saveHistory?.at(-1)?.source === "backend" ? storedDraft.hash : null);
let dragState = null;
let spacePressed = false;
let suppressNodeClickUntil = 0;
let pendingResume = null;
let nodeRunMap = {};
let nodePanelMode = "settings";
// Tracks which inspector config cards the user has collapsed. Keyed by a stable
// card key so the state survives the DOM rebuild on every renderInspector call.
const collapsedConfigGroups = new Set();
let activeRunMode = null;
let activeNodeRunId = null;
let nodeRunDialogNodeId = null;
let workflowChatMessages = [];
let workflowChatMessageSequence = 0;
let workflowChatMaximized = false;
let workflowChatPendingReplyId = null;
let workflowChatStreamNodeId = null;
let workflowChatMode = "debug";
let workflowSendMode = "debug";
let requirementSession = loadRequirementSession();
let requirementAbortController = null;
let requirementWatchdogTimer = null;
let restoredChatSession = loadPublishedChatSession();
const publishedChatState = {
  agentUID: "",
  agentID: "",
  chatID: "",
  chats: [],
  nextCursor: "",
  nextBefore: "",
  recoveryTimer: null,
  abortController: null,
  loading: false,
};

let agentSummaries = [];
let pendingCreationFiles = null;
let pendingOntologyBinding = null;
const runLogsView = createRunLogsView({ api, onBack: showSpace });
const ontologyView = createOntologyView({ api, onBack: showSpace, onToast: showToast });
const builderView = createBuilderView({
  api,
  onBack: showSpace,
  onOpenEditor: (agentID) => {
    builderView.deactivate();
    void openAgent(agentID);
  },
  showToast,
});
const ontologyBindingPanel = createOntologyBindingPanel({
  api,
  t,
  getBinding: () => state.ontologyBinding ?? null,
  setBinding: (binding) => { state.ontologyBinding = binding; },
  getAgentNodes: () => state.nodes.filter((node) => node.type === "agent"),
  onCommit: () => {
    markDirty();
    syncOntologyBindingButton();
    renderInspector();
    refreshOntologyBindingDialog();
  },
  onRefresh: () => {
    syncOntologyBindingButton();
    refreshOntologyBindingDialog();
  },
});
let toastTimer = null;
let ontologyBindingDialogBody = null;
const storedBackendSave = storedDraft?.saveHistory?.filter((record) => record.source === "backend").at(-1);
const storedSavedAt = Date.parse(storedBackendSave?.saved_at ?? "");
let lastSavedAt = Number.isFinite(storedSavedAt) ? storedSavedAt : null;
let draftPresentation = storedDraft?.hash && storedDraft.hash === lastSyncedHash
  ? { key: "draft.autoSaved", variant: "saved", values: {} }
  : { key: "editor.unsaved", variant: "", values: {} };
const draftAutoSave = createAutoSaveController({
  wait: AUTO_SAVE_DELAY_MS,
  save: ({ reason }) => persistDraft(reason),
  onPending: () => setDraftState("draft.autoSavePending", "pending"),
});

init();

function init() {
  translatePage();
  if (DEPLOYED_MODE) document.getElementById("backToAlitaSense")?.removeAttribute("hidden");
  els.agentName.value = state.agentName;
  els.agentIdInput.value = state.agentId;
  els.sessionIdInput.value = state.sessionId;
  els.debugInput.value = state.debugInput;
  bindEvents();
  bindSpaceEvents();
  bindLanguageSwitchers();
  renderLanguageOptions();
  renderNodePalette();
  renderDraftState();
  if (storedDraft?.hash && storedDraft.hash !== lastSyncedHash) draftAutoSave.markDirty();
  els.runSummary.textContent = t("inspector.notRun");
  render();
  applyEntryModeControls();
  if (requirementSession?.status === "running") {
    void restoreRequirementSession();
  } else if (ENTRY_VIEW === "builder") {
    showBuilder();
  } else if (ENTRY_AGENT_ID && (!ENTRY_MODE || ENTRY_MODE === "editor")) {
    void openAgent(ENTRY_AGENT_ID);
  } else {
    showSpace();
  }
  void loadModelProviders();
  void loadUICatalog();
}

function applyEntryModeControls() {
  if (!ALITA_AGENT_ENTRY) return;
  for (const element of [els.runDebugButton, els.nodeRunButton, els.startWorkflowRun, els.startNodeRun, els.publishButton]) {
    if (!element) continue;
    element.disabled = true;
    element.hidden = true;
  }
}

function bindLanguageSwitchers() {
  for (const switcher of els.languageSwitchers) {
    switcher.addEventListener("change", () => changeLocale(switcher.value));
  }
}

function changeLocale(nextLocale) {
  const previousDefaults = Object.fromEntries(Object.keys(NODE_DEFS).map((type) => [type, NODE_DEFS[type].defaultName]));
  setLocale(nextLocale);
  translateDefaultNodeNames(previousDefaults);
  translatePage();
  renderLanguageOptions();
  renderNodePalette();
  render();
  renderDraftState();
  renderWorkflowDebugChat();
  refreshRunSummaryLocale();
  refreshOpenDialogLocale();
  runLogsView.localeChanged();
  ontologyView.localeChanged?.();
  builderView.localeChanged();
  els.runDebugButtonLabel.textContent = activeRunMode === "workflow" ? t("editor.running") : t("editor.debugRun");
  if (els.spaceView.classList.contains("active")) renderAgentList(els.agentSearch.value);
}

function renderLanguageOptions() {
  const locales = listCatalogLocales();
  const options = locales.length
    ? locales
    : supportedLocales().map((id) => ({ id, label: id === "zh-CN" ? "简体中文" : "English" }));
  for (const switcher of els.languageSwitchers) {
    switcher.innerHTML = "";
    for (const locale of options) {
      const option = document.createElement("option");
      option.value = locale.id;
      option.textContent = locale.label;
      switcher.append(option);
    }
    switcher.value = currentLocale();
  }
}

function renderNodePalette() {
  document.querySelectorAll(".node-palette").forEach((button) => {
    const definition = NODE_DEFS[button.dataset.nodeType];
    if (!definition) return;
    button.querySelector('[data-node-catalog="name"]').textContent = definition.label;
    button.querySelector('[data-node-catalog="short"]').textContent = definition.shortDescription;
  });
}

function bindSpaceEvents() {
  els.backButton.addEventListener("click", showSpace);
  els.newAgentButton.addEventListener("click", openCreateDialog);
  els.openBuilderButton.addEventListener("click", showBuilder);
  els.openRunLogsButton.addEventListener("click", () => showRunLogs("logs"));
  els.openOntologyButton.addEventListener("click", () => showOntology());
  els.closeCreateDialog.addEventListener("click", closeCreateDialog);
  els.createDialog.addEventListener("click", (event) => {
    if (event.target === els.createDialog) closeCreateDialog();
  });
  els.closeWorkflowRunDialog.addEventListener("click", closeWorkflowRunDialog);
  els.cancelWorkflowRun.addEventListener("click", () => {
    if (workflowChatMode === "published") {
      void createPublishedChat();
      return;
    }
    clearWorkflowDebugChat();
  });
  els.publishedChatHistoryButton.addEventListener("click", togglePublishedChatHistory);
  els.publishedChatHistoryClose.addEventListener("click", closePublishedChatHistory);
  els.publishedChatNewButton.addEventListener("click", () => void createPublishedChat());
  els.publishedChatHistoryMore.addEventListener("click", () => void loadPublishedChatList(true));
  els.publishedChatLoadOlder.addEventListener("click", () => void loadPublishedChatMessages(true));
  els.maximizeWorkflowRunDialog.addEventListener("click", toggleWorkflowDebugMaximize);
  els.workflowRunForm.addEventListener("submit", (event) => {
    event.preventDefault();
    state.debugInput = els.debugInput.value;
    if (workflowChatMode === "published") {
      void runPublishedChat();
    } else if (workflowSendMode === "requirement" && requirementSession?.status === "running") {
      stopRequirementChange("stopped");
    } else if (workflowSendMode === "requirement") {
      void runRequirementChange();
    } else {
      void runDebug();
    }
  });
  for (const button of els.workflowSendModeButtons) {
    button.addEventListener("click", () => setWorkflowSendMode(button.dataset.workflowSendMode));
  }
  els.debugInput.addEventListener("keydown", (event) => {
    if (event.key !== "Enter" || event.shiftKey || event.isComposing) return;
    event.preventDefault();
    els.workflowRunForm.requestSubmit();
  });
  els.closeNodeRunDialog.addEventListener("click", closeNodeRunDialog);
  els.cancelNodeRun.addEventListener("click", closeNodeRunDialog);
  els.nodeRunDialog.addEventListener("click", (event) => {
    if (event.target === els.nodeRunDialog) closeNodeRunDialog();
  });
  els.nodeRunForm.addEventListener("submit", (event) => {
    event.preventDefault();
    const nodeId = nodeRunDialogNodeId;
    if (!nodeId) return;
    const node = state.nodes.find((candidate) => candidate.id === nodeId);
    const variables = node ? nodeInputVariables(node) : [];

    if (variables.length > 0) {
      const overrides = {};
      let firstEmpty = null;
      for (const variable of variables) {
        const field = els.nodeRunVariableList.querySelector(
          `textarea[data-variable-name="${CSS.escape(variable.name)}"]`,
        );
        const raw = field ? field.value.trim() : "";
        if (!raw) {
          firstEmpty = firstEmpty ?? field;
          continue;
        }
        overrides[variable.name] = parseRunInput(field.value);
      }
      if (firstEmpty) {
        showToast(t("nodeRun.variablesRequired"), "error");
        firstEmpty.focus();
        return;
      }
      closeNodeRunDialog();
      void runSingleNode(nodeId, "", overrides);
      return;
    }

    const input = parseRunInput(els.nodeDebugInput.value);
    closeNodeRunDialog();
    void runSingleNode(nodeId, input);
  });
  document.querySelectorAll("[data-create-action]").forEach((button) => {
    button.addEventListener("click", () => void handleCreateAction(button.dataset.createAction));
  });
  document.querySelectorAll("[data-source-tab]").forEach((tab) => {
    tab.addEventListener("click", () => {
      document.querySelectorAll("[data-source-tab]").forEach((t) => t.classList.remove("active"));
      tab.classList.add("active");
      document.querySelectorAll("[data-source-panel]").forEach((p) => { p.hidden = p.dataset.sourcePanel !== tab.dataset.sourceTab; });
    });
  });
  els.dslFileInput.addEventListener("change", importDSLFile);
  els.agentSearch.addEventListener("input", () => renderAgentList(els.agentSearch.value));
  els.statusFilter.addEventListener("change", () => renderAgentList(els.agentSearch.value));
  els.sortFilter.addEventListener("change", () => renderAgentList(els.agentSearch.value));
  window.addEventListener("keydown", (event) => {
    if (
      els.spaceView.classList.contains("active") &&
      (event.metaKey || event.ctrlKey) &&
      event.key.toLowerCase() === "k"
    ) {
      event.preventDefault();
      els.agentSearch.focus();
    }
    if (event.key === "Escape") {
      if (!els.nodeRunDialog.hidden) closeNodeRunDialog();
      else if (!els.workflowRunDialog.hidden) closeWorkflowRunDialog();
      else if (!els.createDialog.hidden) closeCreateDialog();
    }
  });
}

async function showSpace() {
  await flushDraftBeforeTransition();
  closeCreateDialog();
  closeWorkflowRunDialog();
  closeNodeRunDialog();
  els.spaceView.classList.add("active");
  builderView.deactivate();
  els.logsView.classList.remove("active");
  els.ontologyView.classList.remove("active");
  els.editorView.classList.remove("active");
  fetchAgents();
}

function showEditor() {
  els.editorView.classList.add("active");
  els.spaceView.classList.remove("active");
  builderView.deactivate();
  els.logsView.classList.remove("active");
  els.ontologyView.classList.remove("active");
  render();
}

function showOntology() {
  closeCreateDialog();
  closeWorkflowRunDialog();
  closeNodeRunDialog();
  els.ontologyView.classList.add("active");
  els.spaceView.classList.remove("active");
  builderView.deactivate();
  els.logsView.classList.remove("active");
  els.editorView.classList.remove("active");
  void ontologyView.activate();
}

function showRunLogs(mode) {
  closeCreateDialog();
  closeWorkflowRunDialog();
  closeNodeRunDialog();
  els.logsView.classList.add("active");
  els.spaceView.classList.remove("active");
  builderView.deactivate();
  els.ontologyView.classList.remove("active");
  els.editorView.classList.remove("active");
  runLogsView.setAgents(agentSummaries);
  runLogsView.activate(mode);
}

function showBuilder() {
  closeCreateDialog();
  closeWorkflowRunDialog();
  closeNodeRunDialog();
  els.spaceView.classList.remove("active");
  els.logsView.classList.remove("active");
  els.ontologyView.classList.remove("active");
  els.editorView.classList.remove("active");
  void builderView.activate();
}

async function showRunLogDetail(runId) {
  closeCreateDialog();
  closeWorkflowRunDialog();
  closeNodeRunDialog();
  els.logsView.classList.add("active");
  els.spaceView.classList.remove("active");
  els.ontologyView.classList.remove("active");
  els.editorView.classList.remove("active");
  runLogsView.setAgents(agentSummaries);
  await runLogsView.openRun(runId);
}

async function fetchAgents() {
  els.agentCountLabel.textContent = t("common.loading");
  renderAgentSkeletons();
  try {
    const data = await api.listAgents();
    agentSummaries = data.agents ?? [];
  } catch (error) {
    agentSummaries = [];
  }
  runLogsView.setAgents(agentSummaries);
  renderAgentList(els.agentSearch.value);
}

async function loadModelProviders() {
  try {
    const payload = await api.listModelProviders();
    setModelProviders(payload.providers ?? []);
    modelProviderStatus = Object.fromEntries(listModelProviders().map((provider) => [provider.id, provider]));
    const previousConfigs = JSON.stringify(state.nodes.filter((node) => node.type === "agent").map((node) => node.config));
    for (const node of state.nodes) {
      if (node.type === "agent") reconcileAgentModelConfig(node.config);
    }
    const nextConfigs = JSON.stringify(state.nodes.filter((node) => node.type === "agent").map((node) => node.config));
    if (previousConfigs !== nextConfigs && els.editorView.classList.contains("active")) markDirty();
    render();
  } catch (error) {
    setModelProviders([]);
    modelProviderStatus = { _error: String(error.message ?? error) };
    if (els.editorView.classList.contains("active")) renderInspector();
  }
}

async function loadUICatalog() {
  const previousDefaults = Object.fromEntries(Object.keys(NODE_DEFS).map((type) => [type, NODE_DEFS[type].defaultName]));
  try {
    setUICatalog(await api.getUICatalog());
  } catch {
    setUICatalog(null);
  }
  translateDefaultNodeNames(previousDefaults);
  renderLanguageOptions();
  renderNodePalette();
  render();
  if (els.spaceView.classList.contains("active")) renderAgentList(els.agentSearch.value);
}

function renderAgentList(query) {
  const filter = (query ?? "").trim().toLowerCase();
  const status = els.statusFilter.value;
  const sort = els.sortFilter.value;
  const items = agentSummaries
    .filter((agent) => {
      const matchesSearch =
        !filter || agentDisplayName(agent.agent_id).toLowerCase().includes(filter) || agent.agent_id.toLowerCase().includes(filter);
      const published = agent.state === "published" || agent.has_published;
      const matchesStatus = status === "all" || (status === "published" ? published : !published);
      return matchesSearch && matchesStatus;
    })
    .sort((left, right) => {
      if (sort === "name") return agentDisplayName(left.agent_id).localeCompare(agentDisplayName(right.agent_id), currentLocale());
      if (sort === "nodes") return right.node_count - left.node_count;
      const rightTime = right.published_at ? new Date(right.published_at).getTime() : 0;
      const leftTime = left.published_at ? new Date(left.published_at).getTime() : 0;
      return rightTime - leftTime;
    });
  els.agentCountLabel.textContent = t("space.count", { visible: items.length, total: agentSummaries.length });
  els.agentList.innerHTML = "";

  if (!items.length) {
    els.agentList.append(spaceEmptyState(agentSummaries.length === 0));
    return;
  }
  for (const agent of items) {
    els.agentList.append(renderAgentCard(agent));
  }
}

function renderAgentCard(agent) {
  const card = document.createElement("article");
  card.className = "agent-card";
  const name = agentDisplayName(agent.agent_id);
  const published = agent.state === "published" || agent.has_published;
  const publishedAt = agent.published_at
    ? new Date(agent.published_at).toLocaleDateString(currentLocale(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })
    : null;

  card.innerHTML = `
    <div class="agent-card-head">
      <div class="agent-avatar">
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <rect x="5" y="7" width="14" height="11" rx="3"></rect>
          <path d="M12 4v3M9 12h.01M15 12h.01M9 15h6"></path>
        </svg>
      </div>
      <span class="agent-card-menu" aria-hidden="true">
        <svg viewBox="0 0 24 24"><circle cx="5" cy="12" r="1"></circle><circle cx="12" cy="12" r="1"></circle><circle cx="19" cy="12" r="1"></circle></svg>
      </span>
    </div>
    <div class="agent-main">
      <div class="agent-name-row">
        <span class="agent-name"></span>
        <span class="pill chatflow"></span>
        <span class="pill ${published ? "published" : "draft"}"></span>
      </div>
      <div class="agent-id"></div>
      <div class="agent-desc"></div>
    </div>
    <div class="agent-card-foot">
      <div class="agent-meta"></div>
      <div class="agent-card-actions">
        ${published ? `<button class="button secondary agent-chat" type="button"></button>` : ""}
        <button class="agent-open" type="button"><span></span><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 6 6-6 6"></path></svg></button>
      </div>
    </div>
  `;
  card.querySelector(".agent-name").textContent = name;
  card.querySelector(".pill.chatflow").textContent = applicationType("chatflow").label;
  card.querySelector(`.pill.${published ? "published" : "draft"}`).textContent = t(published ? "space.published" : "space.draft");
  card.querySelector(".agent-id").textContent = agent.agent_id;
  card.querySelector(".agent-desc").textContent = t("space.cardDescription", {
    nodes: agent.node_count,
    agents: agent.agent_node_count,
    description: applicationType("chatflow").detail,
  });
  card.querySelector(".agent-meta").textContent = publishedAt ? t("space.publishedAt", { date: publishedAt }) : t("space.draftOnly");
  if (published) card.querySelector(".agent-chat").textContent = t("space.openChat");
  card.querySelector(".agent-open span").textContent = t("space.openEditor");

  card.querySelector(".agent-open").addEventListener("click", () => openAgent(agent.agent_id));
  card.querySelector(".agent-chat")?.addEventListener("click", () => openPublishedChat(agent));
  return card;
}

function spaceEmptyState(noAgentsAtAll) {
  const wrapper = document.createElement("div");
  wrapper.className = `empty-card${noAgentsAtAll ? " welcome-empty-card" : ""}`;
  if (!noAgentsAtAll) {
    wrapper.innerHTML = `
      <div class="empty-card-inner">
        <div class="empty-icon">
          <svg viewBox="0 0 24 24"><path d="M5 6h14M7 10h10M9 14h6M10 18h4"></path></svg>
        </div>
        <h3></h3>
        <p></p>
      </div>
    `;
    wrapper.querySelector("h3").textContent = t("space.emptySearchTitle");
    wrapper.querySelector("p").textContent = t("space.emptySearchDescription");
    return wrapper;
  }
  wrapper.innerHTML = `
    <div class="empty-card-inner welcome-card-inner">
      <div class="empty-icon welcome-icon">
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <rect x="5" y="7" width="14" height="11" rx="3"></rect>
          <path d="M12 4v3M9 12h.01M15 12h.01M9 15h6"></path>
        </svg>
      </div>
      <span class="welcome-kicker"></span>
      <h3></h3>
      <p></p>
      <div class="welcome-steps">
        <div class="welcome-step"><span>1</span><div><strong></strong><small></small></div></div>
        <div class="welcome-step"><span>2</span><div><strong></strong><small></small></div></div>
        <div class="welcome-step"><span>3</span><div><strong></strong><small></small></div></div>
      </div>
      <button class="button primary empty-create-button" type="button">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14"></path></svg>
        <span></span>
      </button>
    </div>
  `;
  wrapper.querySelector(".welcome-kicker").textContent = t("space.welcomeKicker");
  wrapper.querySelector("h3").textContent = t("space.emptyFirstTitle");
  wrapper.querySelector("p").textContent = t("space.emptyFirstDescription");
  const steps = wrapper.querySelectorAll(".welcome-step");
  [
    ["space.welcomeStepCreate", "space.welcomeStepCreateHint"],
    ["space.welcomeStepConfigure", "space.welcomeStepConfigureHint"],
    ["space.welcomeStepRun", "space.welcomeStepRunHint"],
  ].forEach(([titleKey, hintKey], index) => {
    steps[index].querySelector("strong").textContent = t(titleKey);
    steps[index].querySelector("small").textContent = t(hintKey);
  });
  wrapper.querySelector(".empty-create-button span").textContent = t("space.createFirst");
  wrapper.querySelector(".empty-create-button").addEventListener("click", openCreateDialog);
  return wrapper;
}

function renderAgentSkeletons() {
  els.agentList.innerHTML = Array.from({ length: 6 }, () => `
    <div class="agent-card skeleton-card" aria-hidden="true">
      <div class="skeleton-icon"></div>
      <div class="skeleton-line medium"></div>
      <div class="skeleton-line"></div>
      <div class="skeleton-line short"></div>
    </div>
  `).join("");
}

function openCreateDialog() {
  closeWorkflowRunDialog();
  closeNodeRunDialog();
  pendingCreationFiles = null;
  els.ontologyFileInput.value = "";
  els.mappingFileInput.value = "";
  els.dslFileInput.value = "";
  els.createDialog.hidden = false;
  syncDialogBodyState();
  loadOntologySelectOptions();
  window.setTimeout(() => els.createDialog.querySelector("[data-create-action]")?.focus(), 0);
}

function closeCreateDialog() {
  els.createDialog.hidden = true;
  syncDialogBodyState();
}

async function loadOntologySelectOptions() {
  const select = els.ontologySelect;
  select.innerHTML = `<option value="">${t("create.selectLoading")}</option>`;
  try {
    const data = await api.listOntologies();
    const ontologies = (data.ontologies || []).filter((o) => o.status === "published");
    if (ontologies.length === 0) {
      select.innerHTML = `<option value="">${t("create.selectEmpty")}</option>`;
      return;
    }
    select.innerHTML = `<option value="">${t("create.selectPlaceholder")}</option>`;
    for (const ont of ontologies) {
      const option = document.createElement("option");
      option.value = ont.ontology_id;
      option.dataset.version = ont.version || "1";
      option.textContent = `${ont.title || ont.ontology_id} (v${ont.version || "1"})`;
      select.append(option);
    }
  } catch {
    select.innerHTML = `<option value="">${t("create.selectError")}</option>`;
  }
}

function getSelectedOntologySource() {
  const activeTab = els.createDialog.querySelector(".create-source-tab.active");
  const mode = activeTab?.dataset.sourceTab || "registry";
  if (mode === "registry") {
    const select = els.ontologySelect;
    const value = select.value;
    if (!value) return null;
    const option = select.selectedOptions[0];
    return { mode: "binding", ontologyId: value, version: option?.dataset.version || "1" };
  }
  return { mode: "upload" };
}

function openWorkflowRunDialog(mode = "debug") {
  if (activeRunMode === "node") return;
  if (!els.workflowRunDialog.hidden) {
    closeWorkflowRunDialog();
    return;
  }
  workflowChatMode = mode;
  if (workflowChatMode === "published") workflowSendMode = "debug";
  closeCreateDialog();
  closeNodeRunDialog();
  if (workflowChatMode === "published") {
    els.spaceView.classList.remove("active");
    els.logsView.classList.remove("active");
    els.ontologyView.classList.remove("active");
    els.editorView.classList.remove("active");
    document.body.classList.add("published-chat-page");
  }
  els.debugInput.value = state.debugInput;
  els.workflowRunAgentMeta.textContent = state.agentId;
  els.workflowRunSessionMeta.textContent = state.sessionId || "—";
  els.workflowRunDialog.classList.toggle("published-chat", workflowChatMode === "published");
  els.publishedChatHistoryButton.hidden = workflowChatMode !== "published";
  if (workflowChatMode !== "published") closePublishedChatHistory();
  els.workflowSendMode.hidden = workflowChatMode === "published";
  els.workflowRunDialogTitle.textContent = t(workflowChatMode === "published" ? "workflowRun.chatTitle" : "workflowRun.previewTitle");
  syncWorkflowSendModeUI();
  els.workflowRunDialog.hidden = false;
  els.workflowRunDialog.classList.remove("is-maximized");
  els.workflowRunDialog.setAttribute("aria-modal", "true");
  renderWorkflowDebugChat();
  syncDialogBodyState();
  window.setTimeout(() => els.debugInput.focus(), 0);
}

function closeWorkflowRunDialog() {
  if (requirementSession?.status === "running") return;
  const wasPublished = workflowChatMode === "published";
  els.workflowRunDialog.hidden = true;
  workflowChatMode = "debug";
  workflowChatMaximized = false;
  els.workflowRunDialog.classList.remove("is-maximized", "published-chat");
  els.workflowRunDialog.setAttribute("aria-modal", "false");
  els.publishedChatHistoryButton.hidden = true;
  closePublishedChatHistory();
  clearTimeout(publishedChatState.recoveryTimer);
  publishedChatState.abortController?.abort();
  publishedChatState.abortController = null;
  document.body.classList.remove("published-chat-page");
  if (wasPublished) {
    els.spaceView.classList.add("active");
    els.logsView.classList.remove("active");
    els.ontologyView.classList.remove("active");
    els.editorView.classList.remove("active");
    fetchAgents();
  }
  syncDialogBodyState();
}

function openPublishedChat(agent) {
  if (!(agent.state === "published" || agent.has_published)) return;
  closeCreateDialog();
  closeNodeRunDialog();
  publishedChatState.agentUID = agent.agent_uid || agent.agent_id;
  publishedChatState.agentID = agent.agent_id;
  publishedChatState.chatID = "";
  publishedChatState.chats = [];
  publishedChatState.nextCursor = "";
  publishedChatState.nextBefore = "";
  state.agentId = agent.agent_id;
  state.agentName = agentDisplayName(agent.agent_id);
  state.sessionId = "";
  state.debugInput = restoredChatSession.agentUID === publishedChatState.agentUID
    ? restoredChatSession.inputDraft
    : "";
  state.timeline = [];
  nodeRunMap = {};
  pendingResume = null;
  resetWorkflowDebugMessages();
  openWorkflowRunDialog("published");
  void restorePublishedChat();
}

async function runPublishedChat() {
  if (!String(state.debugInput ?? "").trim()) return;
  if (!publishedChatState.agentUID || activeRunMode === "workflow") return;
  try {
    await ensurePublishedChat();
  } catch (error) {
    showToast(error.message ?? String(error), "error");
    return;
  }
  const runInputText = state.debugInput;
  appendWorkflowChatMessage("user", runInputText);
  const replyMessageId = appendWorkflowChatMessage("assistant", "", "running");
  const reply = workflowChatMessages.find((message) => message.id === replyMessageId);
  workflowChatPendingReplyId = replyMessageId;
  updateWorkflowChatMessage(replyMessageId, {
    contentKey: "workflowRun.thinking",
    contentValues: {},
    clientRequestID: newChatRequestID(),
  });
  state.debugInput = "";
  els.debugInput.value = "";
  persistPublishedChatSession();
  pendingResume = null;
  els.runSummary.textContent = t("run.connecting");
  setRunBusy("workflow", true);
  render();
  try {
    publishedChatState.abortController = new AbortController();
    const response = await api.sendChatMessage(
      publishedChatState.chatID,
      runInputText,
      reply.clientRequestID,
      {},
      { signal: publishedChatState.abortController.signal },
    );
    await consumePublishedChatStream(response, reply);
  } catch (error) {
    if (!reply.runId) {
      const message = error.message ?? String(error);
      els.runSummary.textContent = t("run.backendFailed", { error: message });
      updateWorkflowChatMessage(replyMessageId, {
        content: message, contentKey: "", status: "failed",
      });
    } else {
      reply.contentKey = "workflowRun.thinking";
      reply.contentValues = {};
      reply.status = "running";
      updateWorkflowChatMessage(replyMessageId, reply);
      schedulePublishedChatRecovery();
    }
  } finally {
    publishedChatState.abortController = null;
    setRunBusy("workflow", false);
    try {
      await loadPublishedChatMessages();
      await loadPublishedChatList();
    } catch {
      schedulePublishedChatRecovery();
    }
  }
}

async function restorePublishedChat() {
  try {
    await loadPublishedChatList();
    let selected = null;
    if (
      restoredChatSession.agentUID === publishedChatState.agentUID
      && restoredChatSession.chatID
    ) {
      try {
        const result = await api.getChat(restoredChatSession.chatID);
        if (
          result.chat?.status === "active"
          && result.chat.agent_uid === publishedChatState.agentUID
        ) {
          selected = result.chat;
          publishedChatState.chats = uniqueChats([selected, ...publishedChatState.chats]);
        }
      } catch {
        selected = null;
      }
    }
    selected ??= publishedChatState.chats.find((chat) => (
      chat.status === "active" && chat.agent_uid === publishedChatState.agentUID
    ));
    if (!selected) {
      await createPublishedChat();
      return;
    }
    await selectPublishedChat(selected);
  } catch (error) {
    showToast(error.message ?? String(error), "error");
  }
}

async function ensurePublishedChat() {
  if (publishedChatState.chatID) return;
  await createPublishedChat();
}

async function createPublishedChat() {
  if (!publishedChatState.agentUID || publishedChatState.loading) return;
  publishedChatState.loading = true;
  try {
    const result = await api.createChat(
      publishedChatState.agentUID,
      agentDisplayName(publishedChatState.agentID),
    );
    const chat = result.chat;
    publishedChatState.agentUID = chat.agent_uid || publishedChatState.agentUID;
    publishedChatState.chats = [
      chat,
      ...publishedChatState.chats.filter((candidate) => candidate.chat_id !== chat.chat_id),
    ];
    await selectPublishedChat(chat);
  } finally {
    publishedChatState.loading = false;
  }
}

async function loadPublishedChatList(append = false) {
  if (!publishedChatState.agentUID) return;
  const page = await api.listChats({
    status: "active",
    cursor: append ? publishedChatState.nextCursor : "",
    limit: 100,
  });
  const matching = (page.chats ?? []).filter((chat) => (
    chat.agent_uid === publishedChatState.agentUID
  ));
  publishedChatState.chats = append
    ? uniqueChats([...publishedChatState.chats, ...matching])
    : uniqueChats(matching);
  publishedChatState.nextCursor = page.next_cursor || "";
  renderPublishedChatHistory();
}

async function selectPublishedChat(chat) {
  clearTimeout(publishedChatState.recoveryTimer);
  publishedChatState.chatID = chat.chat_id;
  state.sessionId = chat.chat_id;
  els.workflowRunSessionMeta.textContent = chat.chat_id;
  resetWorkflowDebugMessages();
  pendingResume = null;
  publishedChatState.nextBefore = "";
  persistPublishedChatSession();
  renderPublishedChatHistory();
  await loadPublishedChatMessages();
  closePublishedChatHistory();
}

async function loadPublishedChatMessages(appendOlder = false) {
  if (!publishedChatState.chatID) return;
  const page = await api.listChatMessages(publishedChatState.chatID, {
    before: appendOlder ? publishedChatState.nextBefore : "",
    limit: 100,
  });
  const loaded = [...(page.messages ?? [])].reverse().map(messageFromChatRecord);
  workflowChatMessages = appendOlder
    ? [...loaded, ...workflowChatMessages]
    : loaded;
  workflowChatMessageSequence = workflowChatMessages.length;
  publishedChatState.nextBefore = page.next_before || "";
  els.publishedChatLoadOlder.hidden = !publishedChatState.nextBefore;
  pendingResume = pendingResumeFromChatMessages(workflowChatMessages);
  workflowChatPendingReplyId = pendingResume?.replyID
    ?? workflowChatMessages.findLast((message) => message.status === "running")?.id
    ?? null;
  renderWorkflowDebugChat();
  if (workflowChatMessages.some((message) => message.status === "running")) {
    schedulePublishedChatRecovery();
  }
}

async function archivePublishedChat(chatID) {
  await api.archiveChat(chatID);
  publishedChatState.chats = publishedChatState.chats.filter((chat) => chat.chat_id !== chatID);
  if (publishedChatState.chatID === chatID) {
    publishedChatState.chatID = "";
    const next = publishedChatState.chats[0];
    if (next) await selectPublishedChat(next);
    else await createPublishedChat();
  }
  renderPublishedChatHistory();
}

function renderPublishedChatHistory() {
  els.publishedChatHistoryList.innerHTML = "";
  for (const chat of publishedChatState.chats) {
    const row = document.createElement("div");
    row.className = `published-chat-history-row${chat.chat_id === publishedChatState.chatID ? " active" : ""}`;
    const select = document.createElement("button");
    select.type = "button";
    select.className = "published-chat-history-select";
    const title = document.createElement("strong");
    title.textContent = chat.title || agentDisplayName(publishedChatState.agentID);
    const updated = document.createElement("small");
    updated.textContent = new Date(chat.updated_at).toLocaleString(currentLocale(), {
      month: "short", day: "numeric", hour: "2-digit", minute: "2-digit",
    });
    select.append(title, updated);
    select.addEventListener("click", () => void selectPublishedChat(chat));
    const archive = document.createElement("button");
    archive.type = "button";
    archive.className = "icon-button published-chat-history-archive";
    archive.setAttribute("aria-label", t("workflowRun.archiveConversation"));
    archive.title = t("workflowRun.archiveConversation");
    archive.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 7h14M8 7V5h8v2M7 7l1 12h8l1-12M10 11v5M14 11v5" /></svg>';
    archive.addEventListener("click", () => void archivePublishedChat(chat.chat_id));
    row.append(select, archive);
    els.publishedChatHistoryList.append(row);
  }
  els.publishedChatHistoryMore.hidden = !publishedChatState.nextCursor;
}

function consumePublishedChatStream(response, reply) {
  return consumeEventStream(response, (envelope) => {
    const workflowEvent = envelope.workflow_event
      ? normalizeRunEvent(envelope.workflow_event)
      : null;
    const resumed = applyChatStreamEnvelope(reply, envelope, workflowEvent);
    if (resumed) {
      pendingResume = {
        ...resumed,
        prompt: resumed.prompt || t("run.humanConfirmation"),
      };
    } else if (envelope.type === "run_completed") {
      pendingResume = null;
    }
    if (workflowEvent?.status === "success") reply.nodeCount += 1;
    reply.contentKey = "";
    reply.contentValues = {};
    updateWorkflowChatMessage(reply.id, reply);
    if (envelope.type === "run_completed") els.runSummary.textContent = t("run.backendCompleted");
    if (envelope.type === "run_failed" || envelope.type === "run_interrupted") {
      els.runSummary.textContent = t("run.backendFailed", {
        error: envelope.error_message || envelope.error_code,
      });
    }
  });
}

function schedulePublishedChatRecovery() {
  clearTimeout(publishedChatState.recoveryTimer);
  if (workflowChatMode !== "published" || !publishedChatState.chatID) return;
  publishedChatState.recoveryTimer = window.setTimeout(async () => {
    try {
      await loadPublishedChatMessages();
      await loadPublishedChatList();
    } catch {
      schedulePublishedChatRecovery();
    }
  }, 2000);
}

function togglePublishedChatHistory() {
  els.publishedChatHistory.hidden = !els.publishedChatHistory.hidden;
}

function closePublishedChatHistory() {
  els.publishedChatHistory.hidden = true;
}

function uniqueChats(chats) {
  const seen = new Set();
  return chats.filter((chat) => {
    if (!chat?.chat_id || seen.has(chat.chat_id)) return false;
    seen.add(chat.chat_id);
    return true;
  });
}

function clearWorkflowDebugChat() {
  if (activeRunMode === "workflow" || requirementSession?.status === "running") return;
  const channel = currentWorkflowChannel();
  workflowChatMessages = workflowChatMessages.filter((message) => message.channel !== channel);
  if (channel === "requirement") {
    requirementSession = null;
    persistRequirementSession();
  }
  state.sessionId = `session-${Date.now().toString(36).slice(-6)}`;
  els.sessionIdInput.value = state.sessionId;
  els.workflowRunSessionMeta.textContent = state.sessionId;
  markDirty({ affectsExecution: false });
  renderWorkflowDebugChat();
  els.debugInput.focus();
}

function resetWorkflowDebugMessages() {
  workflowChatMessages = [];
  workflowChatMessageSequence = 0;
  workflowChatPendingReplyId = null;
  workflowChatStreamNodeId = null;
  renderWorkflowDebugChat();
}

function currentWorkflowChannel() {
  if (workflowChatMode === "published") return "published";
  return workflowSendMode === "requirement" ? "requirement" : "debug";
}

function setWorkflowSendMode(mode) {
  if (workflowChatMode === "published" || !["debug", "requirement"].includes(mode)) return;
  if (requirementSession?.status === "running" && mode !== "requirement") return;
  workflowSendMode = mode;
  state.debugInput = "";
  els.debugInput.value = "";
  syncWorkflowSendModeUI();
  renderWorkflowDebugChat();
  els.debugInput.focus();
}

function syncWorkflowSendModeUI() {
  const channel = currentWorkflowChannel();
  const requirementRunning = requirementSession?.status === "running";
  for (const button of els.workflowSendModeButtons) {
    const active = button.dataset.workflowSendMode === workflowSendMode;
    button.classList.toggle("active", active);
    button.setAttribute("aria-selected", String(active));
    button.disabled = requirementRunning && !active;
  }
  const published = workflowChatMode === "published";
  const requirement = !published && workflowSendMode === "requirement";
  els.workflowRunDialog.classList.toggle("requirement-mode", requirement);
  els.workflowChatEmptyTitle.textContent = t(published
    ? "workflowRun.publishedEmptyTitle"
    : requirement ? "workflowRun.requirementEmptyTitle" : "workflowRun.emptyTitle");
  els.workflowChatEmptyDescription.textContent = t(published
    ? "workflowRun.publishedEmptyDescription"
    : requirement ? "workflowRun.requirementEmptyDescription" : "workflowRun.emptyDescription");
  els.debugInput.placeholder = t(published
    ? "workflowRun.publishedChatPlaceholder"
    : requirement ? "workflowRun.requirementPlaceholder" : "workflowRun.chatPlaceholder");
  els.workflowRunInputHint.textContent = t(requirement ? "workflowRun.requirementHint" : "workflowRun.inputHint");
  els.debugInput.disabled = requirementRunning;
  els.startWorkflowRun.classList.toggle("requirement-stop", requirementRunning);
  els.startWorkflowRun.classList.toggle("is-running", requirementRunning || activeRunMode === "workflow");
  els.workflowRunSendLabel.textContent = requirementRunning
    ? t("workflowRun.stop")
    : activeRunMode === "workflow" ? t("workflowRun.sending") : t("workflowRun.send");
}

function toggleWorkflowDebugMaximize() {
  workflowChatMaximized = !workflowChatMaximized;
  els.workflowRunDialog.classList.toggle("is-maximized", workflowChatMaximized);
  const key = workflowChatMaximized ? "workflowRun.minimize" : "workflowRun.maximize";
  els.maximizeWorkflowRunDialog.setAttribute("aria-label", t(key));
  els.maximizeWorkflowRunDialog.title = t(key);
}

// nodeInputVariables returns the input variables the user must supply before a
// single-node run. Code nodes expose config.inputs; agent nodes expose
// config.input_mappings whose source is a variable (constant bindings already
// carry a fixed value and need no input). Selectors reference upstream node
// outputs that do not exist in isolation, so the values are collected here and
// sent as input_overrides.
function nodeInputVariables(node) {
  if (node.type === "code") {
    return (node.config.inputs ?? [])
      .filter((binding) => binding.name)
      .map((binding) => ({ name: binding.name }));
  }
  if (node.type === "agent") {
    return (node.config.input_mappings ?? [])
      .filter((binding) => binding.name && !isConstantSource(binding.source))
      .map((binding) => ({ name: binding.name }));
  }
  if (node.type === "tool") {
    return (node.config.inputs ?? [])
      .filter((binding) => binding.name && !isConstantSource(binding.source))
      .map((binding) => ({ name: binding.name }));
  }
  return [];
}

function isConstantSource(source) {
  return String(source ?? "").toLowerCase() === "constant";
}

function openNodeRunDialog() {
  const node = getSelectedNode();
  if (!node || node.type === "end" || activeRunMode || !ensureNodeValid(node)) return;
  closeCreateDialog();
  closeWorkflowRunDialog();
  nodeRunDialogNodeId = node.id;
  els.nodeRunScopeName.textContent = node.name;
  els.nodeRunScopeType.textContent = NODE_DEFS[node.type].label;
  els.nodeRunDialogSubtitle.textContent = t("nodeRun.namedSubtitle", { name: node.name });

  const variables = nodeInputVariables(node);
  renderNodeRunVariables(variables);
  const hasVariables = variables.length > 0;
  els.nodeRunVariables.hidden = !hasVariables;
  els.nodeDebugInputField.hidden = hasVariables;
  if (!hasVariables) {
    els.nodeDebugInput.value = formatEditableRunInput(inferNodeRunInput(node));
  }

  els.nodeRunDialog.hidden = false;
  syncDialogBodyState();
  window.setTimeout(() => {
    const firstField = hasVariables ? els.nodeRunVariableList.querySelector("textarea") : els.nodeDebugInput;
    firstField?.focus();
  }, 0);
}

function renderNodeRunVariables(variables) {
  els.nodeRunVariableList.innerHTML = "";
  for (const variable of variables) {
    const field = document.createElement("label");
    field.className = "run-variable-field";
    field.dataset.variableName = variable.name;

    const name = document.createElement("span");
    name.className = "run-variable-name";
    name.textContent = variable.name;

    const input = document.createElement("textarea");
    input.rows = 2;
    input.className = "run-variable-input";
    input.dataset.variableName = variable.name;
    input.placeholder = t("nodeRun.variablePlaceholder", { name: variable.name });
    input.setAttribute("aria-label", variable.name);

    field.append(name, input);
    els.nodeRunVariableList.append(field);
  }
}

function closeNodeRunDialog() {
  els.nodeRunDialog.hidden = true;
  nodeRunDialogNodeId = null;
  syncDialogBodyState();
}

function syncDialogBodyState() {
  const hasOpenDialog = !els.createDialog.hidden || !els.workflowRunDialog.hidden || !els.nodeRunDialog.hidden;
  document.body.classList.toggle("dialog-open", hasOpenDialog);
}

function appendWorkflowChatMessage(role, content, status = "completed", channel = currentWorkflowChannel()) {
  workflowChatMessageSequence += 1;
  const message = {
    id: `workflow-chat-${workflowChatMessageSequence}`,
    role,
    channel,
    content,
    think: "",
    contentKey: "",
    contentValues: {},
    status,
    createdAt: Date.now(),
    nodeCount: 0,
    runId: "",
  };
  workflowChatMessages.push(message);
  renderWorkflowDebugChat();
  return message.id;
}

function updateWorkflowChatMessage(messageId, updates) {
  const message = workflowChatMessages.find((candidate) => candidate.id === messageId);
  if (!message) return;
  Object.assign(message, updates);
  if (message.channel === "requirement") persistRequirementSession();
  renderWorkflowDebugChat();
}

function renderWorkflowDebugChat() {
  if (!els.workflowChatMessages || !els.workflowChatEmpty) return;
  const channel = currentWorkflowChannel();
  const visibleMessages = workflowChatMessages.filter((message) => (message.channel ?? "debug") === channel);
  els.workflowChatEmpty.hidden = visibleMessages.length > 0;
  els.workflowChatMessages.innerHTML = "";
  for (const message of visibleMessages) {
    const article = document.createElement("article");
    article.className = `workflow-chat-message ${message.role} ${message.status}`.trim();
    article.dataset.messageId = message.id;

    const header = document.createElement("div");
    header.className = "workflow-chat-message-header";
    const identity = document.createElement("span");
    identity.className = "workflow-chat-identity";
    identity.textContent = message.role === "user"
      ? t("workflowRun.you")
      : t(message.channel === "requirement" ? "workflowRun.builder" : "workflowRun.assistant");
    const time = document.createElement("time");
    time.dateTime = new Date(message.createdAt).toISOString();
    time.textContent = new Date(message.createdAt).toLocaleTimeString(currentLocale(), { hour: "2-digit", minute: "2-digit" });
    header.append(identity, time);

    const bubble = document.createElement("div");
    bubble.className = "workflow-chat-bubble";
    const hasStreamingContent = message.status === "running" && !message.contentKey && message.content !== "";
    if (message.status === "running" && !hasStreamingContent) {
      const spinner = document.createElement("span");
      spinner.className = "workflow-chat-thinking";
      spinner.setAttribute("aria-hidden", "true");
      bubble.append(spinner);
    }
    const content = document.createElement("div");
    content.className = "workflow-chat-content";
    if (hasStreamingContent) content.classList.add("is-typing");
    if (message.contentKey) {
      content.textContent = t(message.contentKey, message.contentValues);
    } else if (message.role === "assistant" && message.status !== "running") {
      content.append(renderChatMarkdown(workflowReplyText(message.content)));
    } else {
      content.textContent = workflowReplyText(message.content) || formatRunValue(message.content);
    }
    bubble.append(content);
    if (message.role === "assistant" && message.status === "running") {
      // The think bar takes its own full-width row below the status/content
      // row instead of squeezing into the bubble's flex line.
      if (typeof message.think === "string" && message.think !== "") {
        bubble.append(renderChatThinkDetails(message.think, true));
      }
      for (const panel of workflowChatTodoPanels(message)) bubble.append(panel);
    } else if (message.role === "assistant" && message.status === "completed") {
      appendChatDisplayExtras(bubble, message);
    }

    article.append(header, bubble);
    if (message.role === "assistant" && message.status === "waiting" && pendingResume?.runId === message.runId) {
      article.append(renderWorkflowChatResumeControls());
    }
    if (message.channel !== "requirement" && message.role === "assistant" && message.status !== "running" && message.nodeCount > 0) {
      const meta = document.createElement("button");
      meta.type = "button";
      meta.className = "workflow-chat-trace-link";
      meta.textContent = t("workflowRun.traceSummary", { count: message.nodeCount });
      meta.addEventListener("click", async () => {
        if (message.runId) {
          await showRunLogDetail(message.runId);
          return;
        }
        const publishedTrace = workflowChatMode === "published";
        closeWorkflowRunDialog();
        // Published chat is rendered as a full-page surface.  Closing it
        // must return to the editor before selecting the debug trace; otherwise
        // the debug panel is rendered while its parent view is still hidden.
        if (publishedTrace) els.editorView.classList.add("active");
        setActiveTab("debug");
        render();
      });
      article.append(meta);
    }
    els.workflowChatMessages.append(article);
  }
  els.workflowChatMessages.scrollTop = els.workflowChatMessages.scrollHeight;
}

// renderChatThinkDetails builds the collapsible think bar. It is collapsed by
// default (no `open` attribute); while streaming the summary carries a small
// "thinking" status on the right and the body a blinking caret after the
// accumulated text.
function renderChatThinkDetails(thinkText, streaming = false) {
  const details = document.createElement("details");
  details.className = "workflow-chat-think";
  const summary = document.createElement("summary");
  const chevron = document.createElement("span");
  chevron.className = "think-chevron";
  chevron.setAttribute("aria-hidden", "true");
  chevron.textContent = "▸";
  const label = document.createElement("span");
  label.className = "workflow-chat-think-label";
  label.textContent = t("workflowRun.thinkLabel");
  summary.append(chevron, label);
  if (streaming) {
    const status = document.createElement("span");
    status.className = "workflow-chat-think-status";
    const dot = document.createElement("span");
    dot.className = "workflow-chat-think-status-dot";
    dot.setAttribute("aria-hidden", "true");
    status.append(dot, document.createTextNode(t("workflowRun.thinkStreaming")));
    summary.append(status);
  }
  const body = document.createElement("div");
  body.className = "workflow-chat-think-body";
  body.textContent = thinkText;
  if (streaming) {
    const caret = document.createElement("span");
    caret.className = "typing-caret";
    caret.setAttribute("aria-hidden", "true");
    body.append(caret);
  }
  details.append(summary, body);
  return details;
}

function todoPanelLabels() {
  return {
    title: t("todo.title"),
    progress: (viewModel) => t("todo.progress", { done: viewModel.done, total: viewModel.total }),
    statusLabel: (status) => t(`todo.status.${status}`),
  };
}

// workflowChatTodoPanels collects the live todo snapshots for the run a chat
// message belongs to, so the running assistant bubble tracks todo_update
// events and full re-renders show the same state.
function workflowChatTodoPanels(message) {
  if (message.channel === "requirement") {
    return Array.isArray(message.todos) && message.todos.length
      ? [buildTodoPanel(message.todos, todoPanelLabels())]
      : [];
  }
  const panels = [];
  for (const record of Object.values(nodeRunMap)) {
    if (!Array.isArray(record?.todos) || record.todos.length === 0) continue;
    if (message.runId && record.runId !== message.runId) continue;
    panels.push(buildTodoPanel(record.todos, todoPanelLabels()));
  }
  return panels;
}

// appendChatDisplayExtras renders the final assistant message extras the End
// node opted into via end_config.chat_display: a collapsible think block
// (the accumulated think_delta buffer, falling back to the completed output's
// think field) and the final todo panel, both read from the source agent's
// run state.
function appendChatDisplayExtras(bubble, message) {
  const chatDisplay = findChatDisplaySource(state.nodes);
  if (!chatDisplay) return;
  const record = nodeRunMap[chatDisplay.nodeId];
  if (!record || (message.runId && record.runId !== message.runId)) return;
  const output = record.output && typeof record.output === "object" && !Array.isArray(record.output)
    ? record.output
    : {};
  const think = typeof message.think === "string" && message.think.trim() !== ""
    ? message.think
    : typeof output.think === "string"
      ? output.think
      : "";
  if (chatDisplay.think && think.trim() !== "") {
    bubble.append(renderChatThinkDetails(think));
  }
  const todos = Array.isArray(record.todos) && record.todos.length
    ? record.todos
    : Array.isArray(output.todos) && output.todos.length
      ? output.todos
      : null;
  if (chatDisplay.todolist && todos) {
    bubble.append(buildTodoPanel(todos, todoPanelLabels()));
  }
}

function renderWorkflowChatResumeControls() {
  const form = document.createElement("form");
  form.className = "workflow-chat-resume-form";
  const input = document.createElement("input");
  input.className = "workflow-chat-resume-input";
  input.placeholder = t("run.humanInputPlaceholder");
  input.value = "approved";
  const submit = document.createElement("button");
  submit.className = "button primary compact-button";
  submit.type = "submit";
  submit.textContent = t("run.resume");
  form.append(input, submit);

  const options = document.createElement("div");
  options.className = "workflow-chat-resume-options";
  for (const option of pendingResume?.options ?? []) {
    const optionButton = document.createElement("button");
    optionButton.type = "button";
    optionButton.className = "button secondary compact-button";
    optionButton.textContent = option.label ?? option.id;
    optionButton.addEventListener("click", async () => {
      optionButton.disabled = true;
      await resumeRun(pendingResume.runId, input.value, option);
      optionButton.disabled = false;
    });
    options.append(optionButton);
  }
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    submit.disabled = true;
    await resumeRun(pendingResume.runId, input.value);
    submit.disabled = false;
  });
  if (options.childElementCount > 0) form.prepend(options);
  return form;
}

function workflowChatNodeCount() {
  return countCompletedWorkflowNodes(state.timeline);
}

function workflowChatOutput() {
  const output = findWorkflowEndOutput(state.timeline, state.nodes);
  if (!output.found) {
    return { content: "", contentKey: "workflowRun.completedNoOutput", contentValues: {} };
  }
  return { content: output.value, contentKey: "", contentValues: {} };
}

function renderChatMarkdown(value) {
  const fragment = document.createDocumentFragment();
  const text = String(value ?? "").trim();
  if (!text) {
    fragment.append(document.createTextNode(""));
    return fragment;
  }
  const lines = text.split(/\r?\n/);
  for (let index = 0; index < lines.length;) {
    if (lines[index].trim() === "") {
      index += 1;
      continue;
    }
    const table = readMarkdownTable(lines, index);
    if (table) {
      fragment.append(table.element);
      index = table.nextIndex;
      continue;
    }
    const list = readMarkdownList(lines, index);
    if (list) {
      fragment.append(list.element);
      index = list.nextIndex;
      continue;
    }
    const heading = lines[index].match(/^(#{1,3})\s+(.+)$/);
    if (heading) {
      const level = String(Math.min(3, heading[1].length + 2));
      const element = document.createElement(`h${level}`);
      element.append(renderChatInlineMarkdown(heading[2]));
      fragment.append(element);
      index += 1;
      continue;
    }
    const paragraphLines = [];
    while (index < lines.length && lines[index].trim() !== "" && !readMarkdownTable(lines, index) && !readMarkdownList(lines, index)) {
      paragraphLines.push(lines[index].trim());
      index += 1;
    }
    const paragraph = document.createElement("p");
    paragraph.append(renderChatInlineMarkdown(paragraphLines.join(" ")));
    fragment.append(paragraph);
  }
  return fragment;
}

function readMarkdownTable(lines, start) {
  if (start + 1 >= lines.length || !isMarkdownTableRow(lines[start]) || !/^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[start + 1])) {
    return null;
  }
  const header = splitMarkdownTableRow(lines[start]);
  const rows = [];
  let index = start + 2;
  while (index < lines.length && isMarkdownTableRow(lines[index])) {
    rows.push(splitMarkdownTableRow(lines[index]));
    index += 1;
  }
  const table = document.createElement("table");
  const thead = document.createElement("thead");
  const headerRow = document.createElement("tr");
  for (const cell of header) {
    const th = document.createElement("th");
    th.append(renderChatInlineMarkdown(cell));
    headerRow.append(th);
  }
  thead.append(headerRow);
  const tbody = document.createElement("tbody");
  for (const row of rows) {
    const tr = document.createElement("tr");
    for (let cellIndex = 0; cellIndex < header.length; cellIndex += 1) {
      const td = document.createElement("td");
      td.append(renderChatInlineMarkdown(row[cellIndex] ?? ""));
      tr.append(td);
    }
    tbody.append(tr);
  }
  table.append(thead, tbody);
  return { element: table, nextIndex: index };
}

function isMarkdownTableRow(line) {
  return line.includes("|") && splitMarkdownTableRow(line).length > 1;
}

function splitMarkdownTableRow(line) {
  return line.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map((cell) => cell.trim());
}

function readMarkdownList(lines, start) {
  const match = lines[start].match(/^\s*(-|\d+\.)\s+(.+)$/);
  if (!match) return null;
  const ordered = /\d+\./.test(match[1]);
  const list = document.createElement(ordered ? "ol" : "ul");
  let index = start;
  while (index < lines.length) {
    const itemMatch = lines[index].match(/^\s*(-|\d+\.)\s+(.+)$/);
    if (!itemMatch || (/\d+\./.test(itemMatch[1]) !== ordered)) break;
    const item = document.createElement("li");
    item.append(renderChatInlineMarkdown(itemMatch[2]));
    list.append(item);
    index += 1;
  }
  return { element: list, nextIndex: index };
}

function renderChatInlineMarkdown(value) {
  const fragment = document.createDocumentFragment();
  const pattern = /(\*\*[^*]+\*\*|`[^`]+`)/g;
  let cursor = 0;
  const text = String(value ?? "");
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

function appendWorkflowChatDelta(event) {
  if (!workflowChatPendingReplyId || event.node_id !== workflowChatStreamNodeId || !event.delta) return;
  const message = workflowChatMessages.find((candidate) => candidate.id === workflowChatPendingReplyId);
  if (!message || message.status !== "running") return;
  if (!message.runId && event.run_id) message.runId = event.run_id;
  message.content = `${message.contentKey ? "" : message.content ?? ""}${event.delta}`;
  message.contentKey = "";
  message.contentValues = {};
  const article = els.workflowChatMessages.querySelector(
    `[data-message-id="${CSS.escape(workflowChatPendingReplyId)}"]`,
  );
  const bubble = article?.querySelector(".workflow-chat-bubble");
  bubble?.querySelector(".workflow-chat-thinking")?.remove();
  const content = bubble?.querySelector(".workflow-chat-content");
  if (content) {
    content.textContent = message.content;
    content.classList.add("is-typing");
  }
  els.workflowChatMessages.scrollTop = els.workflowChatMessages.scrollHeight;
}

function resetWorkflowChatDelta(event) {
  if (!workflowChatPendingReplyId || event.node_id !== workflowChatStreamNodeId) return;
  updateWorkflowChatMessage(workflowChatPendingReplyId, {
    content: "",
    contentKey: "workflowRun.thinking",
    contentValues: {},
    status: "running",
  });
}

// appendWorkflowChatThinkDelta folds a think_delta fragment into the pending
// reply's think buffer and patches the live think panel in place. The panel
// stays collapsed while streaming; users expand it to watch the typewriter.
function appendWorkflowChatThinkDelta(event) {
  if (!workflowChatPendingReplyId || !event.delta) return;
  const message = workflowChatMessages.find((candidate) => candidate.id === workflowChatPendingReplyId);
  if (!message || message.status !== "running") return;
  if (!message.runId && event.run_id) message.runId = event.run_id;
  message.think = `${message.think ?? ""}${event.delta}`;
  const article = els.workflowChatMessages.querySelector(
    `[data-message-id="${CSS.escape(workflowChatPendingReplyId)}"]`,
  );
  const thinkBody = article?.querySelector(".workflow-chat-think-body");
  if (!thinkBody) {
    // First fragment: the panel does not exist yet, re-render to create it.
    renderWorkflowDebugChat();
    return;
  }
  // Follow the stream inside the think box only when the user is already
  // pinned to its bottom; manual scrolling up must not yank the view back.
  const follow = isPinnedToBottom(thinkBody.scrollTop, thinkBody.clientHeight, thinkBody.scrollHeight);
  thinkBody.textContent = message.think;
  const caret = document.createElement("span");
  caret.className = "typing-caret";
  caret.setAttribute("aria-hidden", "true");
  thinkBody.append(caret);
  if (follow) thinkBody.scrollTop = thinkBody.scrollHeight;
}

async function handleCreateAction(action) {
  try {
    const source = getSelectedOntologySource();
    if (source && source.mode === "binding") {
      // Use ontology_binding from registry
      pendingCreationFiles = null;
      pendingOntologyBinding = { ontology_id: source.ontologyId, version: source.version };
    } else {
      // Upload mode - require files
      pendingCreationFiles = await readOntologyFilePair(
        els.ontologyFileInput.files?.[0],
        els.mappingFileInput.files?.[0],
      );
      pendingOntologyBinding = null;
    }
    if (action === "import") {
      els.dslFileInput.click();
      return;
    }
    await flushDraftBeforeTransition();
    resetToNewAgent(action === "template", pendingCreationFiles, pendingOntologyBinding);
  } catch (error) {
    showToast(ttlFileErrorMessage(error), "error");
  }
}

function resetToNewAgent(fromTemplate, files, ontologyBinding) {
  const next = structuredClone(initialState);
  const suffix = Date.now().toString(36);
  next.agentId = `agent-${suffix}`;
  next.agentName = t(fromTemplate ? "draft.templateName" : "draft.unnamed");
  next.sessionId = `session-${suffix.slice(-5)}`;
  next.saveHistory = [];
  next.timeline = [];
  if (ontologyBinding) {
    next.ontologyBinding = ontologyBinding;
    next.ontologyFile = null;
    next.mappingFile = null;
  } else if (files) {
    next.ontologyFile = files.ontology;
    next.mappingFile = files.mapping;
    next.ontologyBinding = null;
  }
  if (!fromTemplate) {
    const agentNode = next.nodes.find((node) => node.type === "agent");
    agentNode.config.system_prompt = "";
    agentNode.config.skill_ids = [];
  }
  draftAutoSave.reset();
  resetWorkflowDebugMessages();
  replaceEditorState(next);
  closeCreateDialog();
  showEditor();
  markDirty();
  showToast(t(fromTemplate ? "draft.createdTemplate" : "draft.createdBlank"));
}

async function importDSLFile() {
  const [file] = els.dslFileInput.files ?? [];
  els.dslFileInput.value = "";
  if (!file) return;
  try {
    const source = getSelectedOntologySource();
    let files = null;
    let binding = null;
    if (source && source.mode === "binding") {
      binding = { ontology_id: source.ontologyId, version: source.version };
    } else {
      files = pendingCreationFiles ?? await readOntologyFilePair(
        els.ontologyFileInput.files?.[0],
        els.mappingFileInput.files?.[0],
      );
    }
    const parsed = JSON.parse(await file.text());
    const dsl = parsed.definition ?? parsed.dsl ?? parsed;
    validateImportedDSL(dsl);
    await flushDraftBeforeTransition();
    state.agentId = dsl.id;
    state.agentName = agentDisplayName(dsl.id);
    state.sessionId = `session-${Date.now().toString(36).slice(-5)}`;
    state.debugInput = "hello";
    state.saveHistory = [];
    draftAutoSave.reset();
    resetWorkflowDebugMessages();
    applyDSLToEditor(dsl);
    if (binding) {
      state.ontologyBinding = binding;
      state.ontologyFile = null;
      state.mappingFile = null;
    } else if (files) {
      state.ontologyFile = files.ontology;
      state.mappingFile = files.mapping;
    }
    lastSyncedHash = null;
    selectedNodeId = state.nodes.find((node) => node.type === "agent")?.id ?? state.nodes[0]?.id ?? null;
    closeCreateDialog();
    showEditor();
    markDirty();
    setDraftState("draft.importedUnsaved", "pending");
    showToast(t("draft.imported", { name: file.name }));
  } catch (error) {
    const message = error instanceof TTLFileError ? ttlFileErrorMessage(error) : (error.message ?? error);
    showToast(t("draft.importFailed", { error: message }), "error");
  }
}

function ttlFileErrorMessage(error) {
  if (error instanceof TTLFileError) return t(`create.fileError.${error.code}`);
  return t("create.fileReadFailed", { error: error?.message ?? error });
}

function validateImportedDSL(dsl) {
  if (!dsl || typeof dsl !== "object") throw new Error(t("validation.invalidObject"));
  if (!dsl.id || typeof dsl.id !== "string") throw new Error(t("validation.missingID"));
  if (!Array.isArray(dsl.nodes) || !Array.isArray(dsl.edges)) throw new Error(t("validation.missingGraph"));
  if (dsl.nodes.length < 3) throw new Error(t("validation.minimumNodes"));
  const supportedTypes = new Set(Object.keys(NODE_DEFS));
  if (dsl.nodes.some((node) => !node.id || !supportedTypes.has(node.type))) throw new Error(t("validation.unsupportedNode"));
}

function replaceEditorState(next) {
  for (const key of Object.keys(state)) delete state[key];
  Object.assign(state, structuredClone(next));
  normalizeState(state);
  lastSyncedHash = null;
  pendingResume = null;
  nodeRunMap = {};
  nodePanelMode = "settings";
  selectedEdgeId = null;
  selectedGroupId = null;
  hasSuccessfulWorkflowRun = false;
  selectedNodeId = state.nodes.find((node) => node.type === "agent")?.id ?? state.nodes[0]?.id ?? null;
}

function showToast(message, variant = "") {
  window.clearTimeout(toastTimer);
  els.toast.textContent = message;
  els.toast.className = `toast ${variant}`.trim();
  els.toast.hidden = false;
  toastTimer = window.setTimeout(() => {
    els.toast.hidden = true;
  }, 3200);
}

function agentDisplayName(agentId) {
  if (agentId === "default-data-query-agent") return t("space.defaultDataQueryAgent");
  return agentId
    .split(/[-_]/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(" ");
}

async function openAgent(agentId) {
  await flushDraftBeforeTransition();
  draftAutoSave.reset();
  resetWorkflowDebugMessages();
  state.agentId = agentId;
  state.agentName = agentDisplayName(agentId);
  els.agentIdInput.value = agentId;
  els.agentName.value = state.agentName;
  const loadResult = await loadAgentIntoEditor(agentId);
  lastSyncedHash = loadResult.loaded && !loadResult.requiresSync ? await contentHash(draftPayload(state)) : null;
  lastSavedAt = null;
  nodeRunMap = {};
  nodePanelMode = "settings";
  selectedEdgeId = null;
  hasSuccessfulWorkflowRun = false;
  selectedNodeId = state.nodes.find((node) => node.type === "agent")?.id ?? state.nodes[0]?.id ?? null;
  setDraftState(loadResult.loaded && !loadResult.requiresSync ? "draft.saved" : "editor.unsaved", loadResult.loaded && !loadResult.requiresSync ? "saved" : "");
  showEditor();
  window.setTimeout(() => fitCanvasView(false), 0);
  if (loadResult.requiresSync) markDirty();
}

function syncOntologyBindingButton() {
  const binding = state.ontologyBinding;
  els.ontologyBindingLabel.textContent = binding
    ? `${t("inspector.ontologyBinding")} · ${binding.ontology_id}`
    : t("inspector.ontologyBinding");
  els.ontologyBindingButton.classList.toggle("has-binding", Boolean(binding));
}

function refreshOntologyBindingDialog() {
  if (!ontologyBindingDialogBody) return;
  ontologyBindingDialogBody.innerHTML = "";
  ontologyBindingDialogBody.append(ontologyBindingPanel.render());
}

function openOntologyBindingDialog() {
  if (ontologyBindingDialogBody) return;
  const backdrop = document.createElement("div");
  backdrop.className = "dialog-backdrop ontology-binding-backdrop";

  const dialog = document.createElement("section");
  dialog.className = "capability-picker ontology-binding-dialog";
  dialog.setAttribute("role", "dialog");
  dialog.setAttribute("aria-modal", "true");

  const header = document.createElement("div");
  header.className = "capability-picker-header";
  const title = document.createElement("h2");
  title.textContent = t("inspector.ontologyBinding");
  const close = document.createElement("button");
  close.type = "button";
  close.className = "icon-button dialog-close";
  close.setAttribute("aria-label", t("common.close"));
  close.innerHTML = `<svg viewBox="0 0 24 24"><path d="m7 7 10 10M17 7 7 17" /></svg>`;
  header.append(title, close);

  const body = document.createElement("div");
  body.className = "capability-picker-body ontology-binding-dialog-body";
  ontologyBindingDialogBody = body;
  body.append(ontologyBindingPanel.render());

  const teardown = () => {
    document.removeEventListener("keydown", onKey);
    ontologyBindingDialogBody = null;
    backdrop.remove();
    els.ontologyBindingButton.focus({ preventScroll: true });
  };
  const onKey = (event) => { if (event.key === "Escape") teardown(); };

  close.addEventListener("click", teardown);
  backdrop.addEventListener("click", (event) => { if (event.target === backdrop) teardown(); });
  document.addEventListener("keydown", onKey);
  dialog.append(header, body);
  backdrop.append(dialog);
  document.body.append(backdrop);
}

function bindEvents() {
  document.querySelectorAll(".node-palette").forEach((button) => {
    button.addEventListener("click", () => addNode(button.dataset.nodeType));
    button.addEventListener("dragstart", (event) => {
      event.dataTransfer.setData("text/plain", button.dataset.nodeType);
      event.dataTransfer.effectAllowed = "copy";
    });
  });

  els.canvas.addEventListener("dragover", (event) => {
    event.preventDefault();
    els.canvas.classList.add("drag-over");
  });

  els.canvas.addEventListener("dragleave", () => {
    els.canvas.classList.remove("drag-over");
  });

  els.canvas.addEventListener("drop", (event) => {
    event.preventDefault();
    els.canvas.classList.remove("drag-over");
    const type = event.dataTransfer.getData("text/plain");
    if (!NODE_DEFS[type]) return;
    const point = canvasPoint(event.clientX, event.clientY);
    addNode(type, point.x - WORKFLOW_NODE_WIDTH / 2, point.y - WORKFLOW_NODE_HEIGHT / 2);
  });

  els.canvas.addEventListener("pointerdown", onCanvasPointerDown);
  els.canvas.addEventListener("wheel", onCanvasWheel, { passive: false });
  els.canvas.querySelector("[data-canvas-control]")?.addEventListener("wheel", (event) => event.stopPropagation());
  els.zoomOutButton.addEventListener("click", () => zoomCanvasByStep(-1));
  els.zoomInButton.addEventListener("click", () => zoomCanvasByStep(1));
  els.zoomSelect.addEventListener("change", () => setCanvasZoom(Number(els.zoomSelect.value)));
  els.fitViewButton.addEventListener("click", fitCanvasView);
  els.autoLayoutButton.addEventListener("click", autoLayoutNodes);
  els.addGroupButton.addEventListener("click", addGroup);
  els.ontologyBindingButton.addEventListener("click", openOntologyBindingDialog);
  els.validationButton.addEventListener("click", () => {
    validationPanelOpen = !validationPanelOpen;
    renderValidationUI();
    renderCanvasVariablePool();
  });
  els.closeValidationPanel.addEventListener("click", () => {
    validationPanelOpen = false;
    renderValidationUI();
    renderCanvasVariablePool();
  });
  els.variablePoolButton.addEventListener("click", () => {
    variablePoolOpen = !variablePoolOpen;
    renderCanvasVariablePool();
  });
  els.closeVariablePool.addEventListener("click", () => {
    variablePoolOpen = false;
    renderCanvasVariablePool();
    els.variablePoolButton.focus({ preventScroll: true });
  });

  window.addEventListener("pointermove", onPointerMove);
  window.addEventListener("pointerup", onPointerEnd);
  window.addEventListener("pointercancel", onPointerEnd);
  window.addEventListener("resize", renderEdges);
  window.addEventListener("keydown", onCanvasKeyDown);
  window.addEventListener("keyup", onCanvasKeyUp);
  window.addEventListener("blur", resetCanvasKeyboardState);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden" && draftAutoSave.isDirty()) void draftAutoSave.flush("visibility");
  });
  window.addEventListener("beforeunload", () => {
    if (draftAutoSave.isDirty()) void draftAutoSave.flush("unload");
  });

  els.agentName.addEventListener("input", () => {
    state.agentName = els.agentName.value.trim() || t("draft.unnamed");
    markDirty({ affectsExecution: false });
  });
  els.agentIdInput.addEventListener("input", () => {
    state.agentId = els.agentIdInput.value.trim() || "default-data-query-agent";
    markDirty({ affectsExecution: false });
  });
  els.sessionIdInput.addEventListener("input", () => {
    state.sessionId = els.sessionIdInput.value.trim();
    markDirty({ affectsExecution: false });
  });
  els.debugInput.addEventListener("input", () => {
    state.debugInput = els.debugInput.value;
    if (workflowChatMode === "published") persistPublishedChatSession();
  });

  els.saveDraftButton.addEventListener("click", () => void saveDraft("manual"));
  els.runDebugButton.addEventListener("click", openWorkflowRunDialog);
  els.nodeRunButton.addEventListener("click", openNodeRunDialog);
  els.publishButton.addEventListener("click", publishAgent);
  els.configTab.addEventListener("click", () => setActiveTab("config"));
  els.debugTab.addEventListener("click", () => setActiveTab("debug"));
  els.nodeSettingsTab.addEventListener("click", () => {
    nodePanelMode = "settings";
    renderInspector();
  });
  els.nodeLastRunTab.addEventListener("click", () => {
    if (!nodeRunMap[selectedNodeId]) return;
    nodePanelMode = "last-run";
    renderInspector();
  });
}

function addNode(type, x, y) {
  if (workflowEditingLocked()) return;
  const count = state.nodes.filter((node) => node.type === type).length + 1;
  const id = `${type}-${Date.now().toString(36)}-${count}`;
  const rect = els.canvas.getBoundingClientRect();
  const visibleCenter = canvasPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
  const fallbackX = visibleCenter.x - WORKFLOW_NODE_WIDTH / 2 + ((state.nodes.length * 18) % 90);
  const fallbackY = visibleCenter.y - WORKFLOW_NODE_HEIGHT / 2 + ((state.nodes.length * 16) % 80);
  const node = {
    id,
    type,
    name: `${NODE_DEFS[type].defaultName} ${count}`,
    x: clamp(Number.isFinite(x) ? x : fallbackX, -100000, 100000),
    y: clamp(Number.isFinite(y) ? y : fallbackY, -100000, 100000),
    status: "idle",
    config: defaultNodeConfig(type, id),
  };
  state.nodes.push(node);
  selectedNodeId = id;
  nodePanelMode = "settings";
  markDirty();
  render();
}

function defaultNodeConfig(type, nodeId) {
  if (type === "agent") {
    return {
      provider: defaultProviderID(),
      model_id: defaultModelID(defaultProviderID()),
      system_prompt: "",
      temperature: 0.3,
      skill_ids: ["ontology_sparql_generation"],
      mcp_server_ids: [],
      hitl: false,
      enable_todo_list: false,
    };
  }
  if (type === "tool") {
    const skill = listSkills()[0];
    return {
      skill_id: skill?.id ?? "",
      tool_name: skill?.tools?.[0]?.id ?? "",
      inputs: [],
      timeout_ms: 30000,
    };
  }
  if (type === "code") {
    return {
      language: "javascript",
      code: "function main(inputs) {\n  return { result: inputs.input };\n}",
      inputs: [],
      outputs: { result: { type: "any" } },
      result_variable: "result",
      timeout_ms: 5000,
    };
  }
  if (type === "if_else") {
    return {
      cases: [{
        id: "case_1",
        logical_operator: "and",
        conditions: [{ selector: ["sys", "input"], operator: "not empty" }],
      }],
      else_case_id: "else",
    };
  }
  if (type === "variable_aggregator") {
    return { variables: [], output_type: "any" };
  }
  if (type === "assigner") {
    return { assignments: [] };
  }
  if (type === "parameter_extractor") {
    return {
      provider: defaultProviderID(),
      model_id: defaultModelID(defaultProviderID()),
      temperature: 0,
      instruction: "",
      query_selector: ["sys", "input"],
      parameters: [{ name: "param_1", type: "string", required: false, description: "" }],
    };
  }
  if (type === "end") {
    return { outputs: [], chat_display: { think: false, todolist: false } };
  }
  return {};
}

function render() {
  validationResult = validateCurrentWorkflow();
  els.agentName.value = state.agentName;
  els.agentIdInput.value = state.agentId;
  els.sessionIdInput.value = state.sessionId;
  els.debugInput.value = state.debugInput;
  renderViewport();
  renderGroups();
  renderNodes();
  renderEdges();
  renderCanvasVariablePool();
  renderInspector();
  renderTimeline();
  els.nodeCount.textContent = t("canvas.nodeCount", { count: state.nodes.length });
  els.saveCount.textContent = t("canvas.saveCount", { count: state.saveHistory.length });
  syncOntologyBindingButton();
  renderValidationUI();
  syncActionAvailability();
  const selected = getSelectedNode();
  els.selectedHint.textContent = selectedGroupId
    ? t("canvas.selectedGroupHint")
    : selectedEdgeId
      ? t("canvas.selectedConnectionHint")
      : selected
        ? t("canvas.selectedHint", { type: NODE_DEFS[selected.type].label })
        : t("canvas.selectHint");
}

function renderViewport() {
  state.viewport = normalizeViewport(state.viewport);
  const { x, y, zoom } = state.viewport;
  els.canvasViewport.style.transform = `translate(${x}px, ${y}px) scale(${zoom})`;
  els.canvas.style.backgroundPosition = `${x - zoom}px ${y - zoom}px`;
  els.canvas.style.backgroundSize = `${22 * zoom}px ${22 * zoom}px`;
  syncZoomControls();
}

function syncZoomControls() {
  const zoom = state.viewport.zoom;
  const exactStep = ZOOM_STEPS.find((step) => Math.abs(step - zoom) < 0.001);
  let customOption = els.zoomSelect.querySelector("[data-custom-zoom]");
  if (exactStep) {
    customOption?.remove();
    els.zoomSelect.value = String(exactStep);
  } else {
    if (!customOption) {
      customOption = document.createElement("option");
      customOption.dataset.customZoom = "true";
      els.zoomSelect.prepend(customOption);
    }
    customOption.value = String(zoom);
    customOption.textContent = `${Math.round(zoom * 100)}%`;
    els.zoomSelect.value = customOption.value;
  }
  els.zoomOutButton.disabled = zoom <= MIN_ZOOM + 0.001;
  els.zoomInButton.disabled = zoom >= MAX_ZOOM - 0.001;
}

function syncNodeSelection() {
  for (const element of els.nodeLayer.querySelectorAll(".workflow-node")) {
    element.classList.toggle("selected", element.dataset.nodeId === selectedNodeId);
  }
  for (const element of els.groupLayer.querySelectorAll(".workflow-group")) {
    element.classList.toggle("selected", element.dataset.groupId === selectedGroupId);
  }
  const selected = getSelectedNode();
  els.selectedHint.textContent = selectedGroupId
    ? t("canvas.selectedGroupHint")
    : selectedEdgeId
    ? t("canvas.selectedConnectionHint")
    : selected
      ? t("canvas.selectedHint", { type: NODE_DEFS[selected.type].label })
      : t("canvas.selectHint");
}

function renderValidationUI() {
  const count = validationResult.issues.length;
  els.validationButton.classList.toggle("invalid", count > 0);
  els.validationButton.classList.toggle("valid", count === 0);
  els.validationButton.setAttribute("aria-expanded", String(validationPanelOpen));
  els.validationButtonLabel.textContent = t(count ? "validation.issueCount" : "validation.passed", { count });
  els.validationCount.textContent = String(count);
  els.validationCount.hidden = count === 0;
  els.validationPanel.hidden = !validationPanelOpen;
  els.validationPanelCount.textContent = String(count);
  els.validationPanelCount.hidden = count === 0;
  els.validationPanelSummary.textContent = t(count ? "validation.summaryInvalid" : "validation.summaryValid", { count });
  els.validationIssueList.innerHTML = "";

  if (!count) {
    els.validationIssueList.append(emptyState(t("validation.noIssues")));
    return;
  }
  for (const issue of validationResult.issues) {
    const node = state.nodes.find((candidate) => candidate.id === issue.nodeId);
    const item = document.createElement("button");
    item.className = "validation-issue-item";
    item.type = "button";
    item.disabled = Boolean(issue.nodeId && !node);
    item.innerHTML = `
      <span class="validation-issue-icon"><svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 3.5 17 16H3L10 3.5Z"></path><path d="M10 7.5v4M10 14h.01"></path></svg></span>
      <span class="validation-issue-copy"><strong></strong><small></small></span>
      ${node ? '<svg class="validation-issue-arrow" viewBox="0 0 20 20" aria-hidden="true"><path d="m8 5 5 5-5 5"></path></svg>' : ""}
    `;
    item.querySelector("strong").textContent = node?.name ?? t("validation.graphIssue");
    item.querySelector("small").textContent = validationIssueMessage(issue);
    if (node) item.addEventListener("click", () => focusValidationIssue(issue));
    els.validationIssueList.append(item);
  }
}

function validationIssueMessage(issue) {
  return t(`validation.${issue.code}`, issue.values);
}

function validateCurrentWorkflow() {
  return validateWorkflow(state, { modelProviders: listModelProviders() });
}

function validateCurrentNode(node) {
  return nodeConfigurationIssues(node, { modelProviders: listModelProviders() });
}

function focusValidationIssue(issue) {
  const node = state.nodes.find((candidate) => candidate.id === issue.nodeId);
  if (!node) return;
  selectedEdgeId = null;
  selectedNodeId = node.id;
  nodePanelMode = "settings";
  const zoom = 1.25;
  state.viewport = {
    x: els.canvas.clientWidth / 2 - (node.x + WORKFLOW_NODE_WIDTH / 2) * zoom,
    y: els.canvas.clientHeight / 2 - (node.y + WORKFLOW_NODE_HEIGHT / 2) * zoom,
    zoom,
  };
  markDirty({ affectsExecution: false });
  render();
}

function ensureWorkflowValid(action) {
  validationResult = validateCurrentWorkflow();
  if (validationResult.valid) return true;
  validationPanelOpen = true;
  const firstIssue = validationResult.issues.find((issue) => state.nodes.some((node) => node.id === issue.nodeId));
  if (firstIssue) focusValidationIssue(firstIssue);
  else render();
  showToast(t(action === "publish" ? "validation.blockedPublish" : "validation.blockedRun", {
    count: validationResult.issues.length,
  }), "error");
  return false;
}

function ensureNodeValid(node) {
  const issues = validateCurrentNode(node);
  if (!issues.length) return true;
  validationResult = validateCurrentWorkflow();
  validationPanelOpen = true;
  selectedEdgeId = null;
  selectedNodeId = node.id;
  nodePanelMode = "settings";
  render();
  showToast(t("validation.blockedNodeRun", {
    name: node.name,
    error: validationIssueMessage(issues[0]),
  }), "error");
  return false;
}

function syncActionAvailability() {
  const requirementRunning = requirementSession?.status === "running";
  const running = Boolean(activeRunMode) || requirementRunning;
  els.runDebugButton.disabled = running || ALITA_AGENT_ENTRY;
  els.nodeRunButton.disabled = running || ALITA_AGENT_ENTRY;
  els.startWorkflowRun.disabled = requirementRunning ? false : running || ALITA_AGENT_ENTRY;
  els.startNodeRun.disabled = running || ALITA_AGENT_ENTRY;
  const publishDisabled = running || ALITA_AGENT_ENTRY || !hasSuccessfulWorkflowRun || !validationResult.valid;
  els.publishButton.disabled = publishDisabled;
  els.publishButton.classList.toggle("disabled", publishDisabled);
  applyEntryModeControls();
}

function renderGroups() {
  els.groupLayer.innerHTML = "";
  for (const group of state.groups) {
    const element = document.createElement("div");
    element.className = `workflow-group${group.id === selectedGroupId ? " selected" : ""}`;
    element.style.transform = `translate(${group.x}px, ${group.y}px)`;
    element.style.width = `${group.width}px`;
    element.style.height = `${group.height}px`;
    element.dataset.groupId = group.id;

    const title = document.createElement("div");
    title.className = "group-title";
    title.textContent = group.name || t("canvas.groupDefaultName");
    title.title = t("canvas.groupRenameHint");
    title.addEventListener("dblclick", (event) => {
      event.stopPropagation();
      startGroupTitleEdit(element, group);
    });
    element.appendChild(title);

    const deleteButton = document.createElement("button");
    deleteButton.className = "group-delete-button";
    deleteButton.type = "button";
    deleteButton.textContent = "×";
    deleteButton.setAttribute("aria-label", t("canvas.deleteGroup"));
    deleteButton.title = t("canvas.deleteGroup");
    deleteButton.addEventListener("pointerdown", (event) => event.stopPropagation());
    deleteButton.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      deleteGroup(group.id);
    });
    element.appendChild(deleteButton);

    const resizeHandle = document.createElement("span");
    resizeHandle.className = "group-resize-handle";
    resizeHandle.setAttribute("aria-hidden", "true");
    resizeHandle.addEventListener("pointerdown", (event) => {
      if (event.button !== 0) return;
      event.preventDefault();
      event.stopPropagation();
      selectGroup(group.id);
      const point = canvasPoint(event.clientX, event.clientY);
      dragState = {
        kind: "group-resize",
        pointerId: event.pointerId,
        groupId: group.id,
        startPointX: point.x,
        startPointY: point.y,
        startWidth: group.width,
        startHeight: group.height,
        moved: false,
      };
      syncNodeSelection();
    });
    element.appendChild(resizeHandle);

    element.addEventListener("pointerdown", (event) => {
      if (![0, 1].includes(event.button)) return;
      if (event.target.closest(".group-resize-handle, .group-delete-button, input")) return;
      event.preventDefault();
      event.stopPropagation();
      if (event.button === 1 || spacePressed) {
        startCanvasPan(event);
        return;
      }
      selectGroup(group.id);
      const point = canvasPoint(event.clientX, event.clientY);
      dragState = {
        kind: "group",
        pointerId: event.pointerId,
        groupId: group.id,
        offsetX: point.x - group.x,
        offsetY: point.y - group.y,
        startX: group.x,
        startY: group.y,
        moved: false,
      };
      renderInspector();
      syncNodeSelection();
    });

    els.groupLayer.appendChild(element);
  }
}

function startGroupTitleEdit(element, group) {
  if (workflowEditingLocked()) return;
  const title = element.querySelector(".group-title");
  if (!title) return;
  const input = document.createElement("input");
  input.className = "group-title-input";
  input.value = group.name;
  input.placeholder = t("canvas.groupNamePlaceholder");
  input.setAttribute("aria-label", t("canvas.addGroup"));
  title.replaceWith(input);
  input.focus();
  input.select();
  let committed = false;
  const commit = (save) => {
    if (committed) return;
    committed = true;
    if (save) {
      const name = input.value.trim();
      if (name && name !== group.name) {
        group.name = name;
        markDirty({ affectsExecution: false });
      }
    }
    renderGroups();
  };
  input.addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      commit(true);
    } else if (event.key === "Escape") {
      event.preventDefault();
      commit(false);
    }
  });
  input.addEventListener("blur", () => commit(true));
  input.addEventListener("pointerdown", (event) => event.stopPropagation());
}

function addGroup() {
  if (workflowEditingLocked()) return;
  const count = state.groups.length + 1;
  const id = `group-${Date.now().toString(36)}-${count}`;
  const rect = els.canvas.getBoundingClientRect();
  const visibleCenter = canvasPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
  const group = {
    id,
    name: `${t("canvas.groupDefaultName")} ${count}`,
    x: clamp(visibleCenter.x - GROUP_DEFAULT_WIDTH / 2, -100000, 100000),
    y: clamp(visibleCenter.y - GROUP_DEFAULT_HEIGHT / 2, -100000, 100000),
    width: GROUP_DEFAULT_WIDTH,
    height: GROUP_DEFAULT_HEIGHT,
  };
  state.groups.push(group);
  selectGroup(id);
  markDirty({ affectsExecution: false });
  render();
  const element = els.groupLayer.querySelector(`[data-group-id="${CSS.escape(id)}"]`);
  if (element) startGroupTitleEdit(element, group);
}

function deleteGroup(groupId) {
  if (workflowEditingLocked()) return;
  const index = state.groups.findIndex((group) => group.id === groupId);
  if (index < 0) return;
  const [removed] = state.groups.splice(index, 1);
  if (selectedGroupId === groupId) selectedGroupId = null;
  markDirty({ affectsExecution: false });
  showToast(t("canvas.groupDeleted", { name: removed.name }));
  render();
}

function renderNodes() {
  els.nodeLayer.innerHTML = "";
  for (const node of state.nodes) {
    const validationIssues = validationResult.byNode.get(node.id) ?? [];
    const element = document.createElement("div");
    element.className = `workflow-node ${node.type} ${node.status || "idle"}${node.id === selectedNodeId ? " selected" : ""}${validationIssues.length ? " invalid" : ""}`;
    element.setAttribute("role", "button");
    element.tabIndex = 0;
    element.style.transform = `translate(${node.x}px, ${node.y}px)`;
    element.dataset.nodeId = node.id;
    element.setAttribute("aria-busy", String(node.status === "running"));
    element.innerHTML = `
      <div class="node-title">
        <span class="node-name"></span>
        <span class="node-title-meta">
          <span class="node-type">${NODE_DEFS[node.type].label}</span>
          <span class="node-running-indicator" aria-hidden="true">
            <svg viewBox="0 0 24 24">
              <circle class="node-spinner-track" cx="12" cy="12" r="8"></circle>
              <path class="node-spinner-lead" d="M12 4a8 8 0 0 1 8 8"></path>
            </svg>
          </span>
          <span class="node-more-menu">
            <button class="node-more-button" type="button" aria-label="${escapeHTML(t("canvas.nodeActions"))}" title="${escapeHTML(t("canvas.nodeActions"))}" aria-expanded="false">⋯</button>
            <span class="node-more-popover" hidden="hidden">
              <button class="node-menu-delete" type="button"></button>
            </span>
          </span>
        </span>
      </div>
      <div class="node-detail"></div>
      <div class="node-status"><span class="status-pill"></span><span>${statusLabel(node.status)}</span></div>
    `;
    appendNodePorts(element, node);
    if (validationIssues.length) element.appendChild(createNodeValidationBadge(node, validationIssues));
    element.querySelector(".node-name").textContent = node.name;
    element.querySelector(".node-detail").textContent = nodeDetail(node);
    const moreButton = element.querySelector(".node-more-button");
    const morePopover = element.querySelector(".node-more-popover");
    const deleteButton = element.querySelector(".node-menu-delete");
    deleteButton.textContent = t("canvas.deleteNode");
    moreButton.addEventListener("pointerdown", (event) => event.stopPropagation());
    moreButton.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      const open = morePopover.hidden;
      morePopover.hidden = !open;
      moreButton.setAttribute("aria-expanded", String(open));
    });
    deleteButton.addEventListener("pointerdown", (event) => event.stopPropagation());
    deleteButton.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      deleteNode(node.id);
    });
    element.addEventListener("click", (event) => {
      event.stopPropagation();
      if (performance.now() < suppressNodeClickUntil) return;
      element.focus({ preventScroll: true });
      selectNode(node.id, true);
      render();
    });
    element.addEventListener("keydown", (event) => {
      if (event.key !== "Enter") return;
      event.preventDefault();
      selectNode(node.id, true);
      render();
    });
    element.addEventListener("pointerdown", (event) => {
      if (![0, 1].includes(event.button)) return;
      event.preventDefault();
      event.stopPropagation();
      if (event.button === 1 || spacePressed) {
        startCanvasPan(event);
        return;
      }
      element.focus({ preventScroll: true });
      selectNode(node.id, true);
      const point = canvasPoint(event.clientX, event.clientY);
      dragState = {
        kind: "node",
        pointerId: event.pointerId,
        nodeId: node.id,
        offsetX: point.x - node.x,
        offsetY: point.y - node.y,
        startX: node.x,
        startY: node.y,
        moved: false,
      };
      renderInspector();
      syncNodeSelection();
    });
    els.nodeLayer.appendChild(element);
  }
}

function createNodeValidationBadge(node, issues) {
  const badge = document.createElement("button");
  badge.className = "node-validation-badge";
  badge.type = "button";
  badge.setAttribute("aria-label", t("validation.nodeIssueCount", { name: node.name, count: issues.length }));
  badge.title = issues.map(validationIssueMessage).join("\n");
  badge.innerHTML = `<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 3.5 17 16H3L10 3.5Z"></path><path d="M10 7.5v4M10 14h.01"></path></svg><span>${issues.length}</span>`;
  badge.addEventListener("pointerdown", (event) => event.stopPropagation());
  badge.addEventListener("click", (event) => {
    event.preventDefault();
    event.stopPropagation();
    validationPanelOpen = true;
    renderValidationUI();
  });
  return badge;
}

function syncNodeValidationState() {
  for (const element of els.nodeLayer.querySelectorAll(".workflow-node")) {
    const node = state.nodes.find((candidate) => candidate.id === element.dataset.nodeId);
    if (!node) continue;
    const issues = validationResult.byNode.get(node.id) ?? [];
    element.classList.toggle("invalid", issues.length > 0);
    element.querySelector(":scope > .node-validation-badge")?.remove();
    if (issues.length) element.appendChild(createNodeValidationBadge(node, issues));
  }
}

function appendNodePorts(element, node) {
  if (node.type !== "trigger") element.appendChild(createNodePort(node, "target", "", 50));
  const handles = sourceHandles(node);
  for (const [index, handle] of handles.entries()) {
    element.appendChild(createNodePort(node, "source", handle.id, ((index + 1) * 100) / (handles.length + 1)));
  }
}

function createNodePort(node, kind, handleID, topPercent) {
  const port = document.createElement("span");
  port.className = `node-port ${kind}`;
  const connected = state.edges.some((edge) =>
    kind === "source"
      ? edge.source === node.id && String(edge.sourceHandle ?? "") === handleID
      : edge.target === node.id,
  );
  port.classList.toggle("connected", connected);
  port.style.top = `${topPercent}%`;
  port.dataset.portKind = kind;
  port.dataset.nodeId = node.id;
  port.dataset.portHandle = handleID;
  if (kind === "source" && handleID) port.dataset.portLabel = handleID;
  port.setAttribute("role", "button");
  port.setAttribute("aria-label", t(kind === "source" ? "canvas.sourcePort" : "canvas.targetPort", {
    name: node.name,
    handle: handleID || t("canvas.defaultPort"),
  }));
  port.title = `${t(kind === "source" ? "canvas.dragSourcePort" : "canvas.dragTargetPort")}${handleID ? ` · ${handleID}` : ""}`;
  port.addEventListener("click", (event) => event.stopPropagation());
  port.addEventListener("pointerdown", (event) => {
    if (event.button !== 0 || spacePressed) return;
    event.preventDefault();
    event.stopPropagation();
    startConnection(event, node, kind, handleID);
  });
  return port;
}

function renderEdges() {
  const width = els.canvas.clientWidth;
  const height = els.canvas.clientHeight;
  els.edgeLayer.setAttribute("viewBox", `0 0 ${width} ${height}`);
  if (selectedEdgeId && !state.edges.some((edge) => edge.id === selectedEdgeId)) selectedEdgeId = null;
  els.edgeLayer.innerHTML = `
    <defs>
      <marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <path d="M 0 0 L 10 5 L 0 10 z" fill="#596170"></path>
      </marker>
      <marker id="arrow-selected" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <path d="M 0 0 L 10 5 L 0 10 z" fill="#7b9aff"></path>
      </marker>
      <marker id="arrow-running" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <path d="M 0 0 L 10 5 L 0 10 z" fill="#5278ff"></path>
      </marker>
    </defs>
  `;
  for (const edge of state.edges) {
    const source = state.nodes.find((node) => node.id === edge.source);
    const target = state.nodes.find((node) => node.id === edge.target);
    if (!source || !target) continue;
    const sourcePoint = portPoint(source, "source", edge.sourceHandle, {
      width: WORKFLOW_NODE_WIDTH,
      height: WORKFLOW_NODE_HEIGHT,
    });
    const targetPoint = portPoint(target, "target", "", {
      width: WORKFLOW_NODE_WIDTH,
      height: WORKFLOW_NODE_HEIGHT,
    });
    const d = bezierPath(sourcePoint, targetPoint);
    const isSelected = edge.id === selectedEdgeId;
    const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
    path.setAttribute("class", `edge${isSelected ? " selected" : ""}`);
    path.setAttribute("d", d);
    path.setAttribute("marker-end", `url(#${isSelected ? "arrow-selected" : "arrow"})`);
    els.edgeLayer.appendChild(path);

    if (edge.sourceHandle) {
      const label = document.createElementNS("http://www.w3.org/2000/svg", "text");
      label.setAttribute("class", "edge-label");
      label.setAttribute("x", String((sourcePoint.x + targetPoint.x) / 2));
      label.setAttribute("y", String((sourcePoint.y + targetPoint.y) / 2 - 8));
      label.textContent = edge.sourceHandle;
      els.edgeLayer.appendChild(label);
    }

    if (source.status === "running" || target.status === "running") {
      const activityPath = document.createElementNS("http://www.w3.org/2000/svg", "path");
      activityPath.setAttribute("class", "edge edge-running");
      activityPath.setAttribute("d", d);
      activityPath.setAttribute("marker-end", "url(#arrow-running)");
      els.edgeLayer.appendChild(activityPath);
    }

    const hitArea = document.createElementNS("http://www.w3.org/2000/svg", "path");
    hitArea.setAttribute("class", "edge-hit-area");
    hitArea.setAttribute("d", d);
    hitArea.dataset.edgeId = edge.id;
    hitArea.addEventListener("pointerdown", (event) => event.stopPropagation());
    hitArea.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      selectEdge(edge.id);
      els.canvas.focus({ preventScroll: true });
      render();
    });
    els.edgeLayer.appendChild(hitArea);

    if (isSelected) appendEdgeDeleteControl(edge, sourcePoint, targetPoint);
  }

  if (dragState?.kind === "connect") {
    const origin = state.nodes.find((node) => node.id === dragState.originNodeId);
    if (origin && dragState.cursor) {
      const originPoint = portPoint(origin, dragState.originKind, dragState.originHandle, {
        width: WORKFLOW_NODE_WIDTH,
        height: WORKFLOW_NODE_HEIGHT,
      });
      const sourcePoint = dragState.originKind === "source" ? originPoint : dragState.cursor;
      const targetPoint = dragState.originKind === "source" ? dragState.cursor : originPoint;
      const preview = document.createElementNS("http://www.w3.org/2000/svg", "path");
      preview.setAttribute("class", "edge connection-preview");
      preview.setAttribute("d", bezierPath(sourcePoint, targetPoint));
      preview.setAttribute("marker-end", "url(#arrow-selected)");
      els.edgeLayer.appendChild(preview);
    }
  }
}

function renderCanvasVariablePool() {
  const selected = getSelectedNode();
  const available = Boolean(selected) && !validationPanelOpen;
  els.variablePoolButton.hidden = !available;
  els.variablePoolButton.setAttribute("aria-expanded", String(available && variablePoolOpen));
  els.variablePoolPanel.hidden = !available || !variablePoolOpen;
  if (!available || !variablePoolOpen) return;
  els.variablePoolContent.innerHTML = "";
  els.variablePoolContent.append(renderVariablePool({ node: selected, nodes: state.nodes, edges: state.edges, t, chatVariables: state.chatVariables }));
}

function appendEdgeDeleteControl(edge, sourcePoint, targetPoint) {
  const group = document.createElementNS("http://www.w3.org/2000/svg", "g");
  group.setAttribute("class", "edge-delete-control");
  group.setAttribute("transform", `translate(${(sourcePoint.x + targetPoint.x) / 2} ${(sourcePoint.y + targetPoint.y) / 2})`);
  group.setAttribute("role", "button");
  group.setAttribute("aria-label", t("canvas.deleteConnection"));
  group.innerHTML = '<circle r="11"></circle><path d="M-3.5-3.5 3.5 3.5M3.5-3.5-3.5 3.5"></path>';
  group.addEventListener("pointerdown", (event) => event.stopPropagation());
  group.addEventListener("click", (event) => {
    event.preventDefault();
    event.stopPropagation();
    deleteEdge(edge.id);
  });
  els.edgeLayer.appendChild(group);
}

function renderInspector() {
  const selected = getSelectedNode();
  const selectedEdge = getSelectedEdge();
  els.configContent.innerHTML = "";
  els.nodeRunContent.innerHTML = "";
  els.nodeRunButton.hidden = !selected || selected.type === "end";
  els.nodeRunButton.disabled = Boolean(activeRunMode);
  if (selectedEdge) {
    const source = state.nodes.find((node) => node.id === selectedEdge.source);
    const target = state.nodes.find((node) => node.id === selectedEdge.target);
    els.configPanelKicker.textContent = "CONNECTION";
    els.configPanelTitle.textContent = t("canvas.connection");
    els.configSubtitle.textContent = `${source?.name ?? selectedEdge.source} → ${target?.name ?? selectedEdge.target}`;
    els.nodePanelTabs.hidden = true;
    els.configContent.hidden = false;
    els.nodeRunContent.hidden = true;
    const summary = document.createElement("div");
    summary.className = "connection-inspector-card";
    const branch = selectedEdge.sourceHandle
      ? `<span>${escapeHTML(t("canvas.branch"))}</span><strong>${escapeHTML(selectedEdge.sourceHandle)}</strong>`
      : "";
    summary.innerHTML = `
      <div><span>${escapeHTML(t("canvas.fromNode"))}</span><strong>${escapeHTML(source?.name ?? selectedEdge.source)}</strong></div>
      <div><span>${escapeHTML(t("canvas.toNode"))}</span><strong>${escapeHTML(target?.name ?? selectedEdge.target)}</strong></div>
      ${branch}
    `;
    const remove = document.createElement("button");
    remove.className = "button ghost connection-delete-button";
    remove.type = "button";
    remove.textContent = t("canvas.disconnect");
    remove.addEventListener("click", () => deleteEdge(selectedEdge.id));
    summary.appendChild(remove);
    els.configContent.append(summary);
    return;
  }
  if (!selected) {
    els.configPanelKicker.textContent = "INSPECTOR";
    els.configPanelTitle.textContent = t("inspector.config");
    els.configSubtitle.textContent = t("inspector.noSelection");
    els.nodePanelTabs.hidden = true;
    els.configContent.hidden = false;
    els.nodeRunContent.hidden = true;
    els.configContent.append(emptyState(t("inspector.selectNode")));
    return;
  }

  const runRecord = nodeRunMap[selected.id] ?? null;
  const isSelectedNodeRunning = activeRunMode === "node" && activeNodeRunId === selected.id;
  els.nodeRunButtonLabel.textContent = isSelectedNodeRunning
    ? t("editor.running")
    : runRecord
      ? t("inspector.rerunNode")
      : t("inspector.runNode");
  els.nodeRunButton.classList.toggle("is-running", isSelectedNodeRunning);
  els.nodeRunButton.setAttribute("aria-busy", String(isSelectedNodeRunning));
  if (!runRecord && nodePanelMode === "last-run") nodePanelMode = "settings";
  els.nodePanelTabs.hidden = !runRecord;
  els.nodeSettingsTab.classList.toggle("active", nodePanelMode === "settings");
  els.nodeLastRunTab.classList.toggle("active", nodePanelMode === "last-run");
  els.nodeLastRunTab.disabled = !runRecord;
  els.nodeRunStatusDot.className = `node-run-status-dot ${runRecord?.status ?? ""}`.trim();
  els.configContent.hidden = nodePanelMode !== "settings";
  els.nodeRunContent.hidden = nodePanelMode !== "last-run";

  if (nodePanelMode === "last-run" && runRecord) {
    els.configPanelKicker.textContent = "NODE TRACE";
    els.configPanelTitle.textContent = t("inspector.lastRun");
    els.configSubtitle.textContent = `${selected.name} · ${statusLabel(runRecord.status)}`;
    els.nodeRunContent.append(renderNodeLastRun(selected, runRecord));
    return;
  }

  els.configPanelKicker.textContent = "INSPECTOR";
  els.configPanelTitle.textContent = t("inspector.config");
  els.configSubtitle.textContent = t("inspector.nodeSubtitle", { type: NODE_DEFS[selected.type].label });
  els.configContent.append(renderNameField(selected));
  const appendOutputs = () => {
    const outputs = renderNodeOutputs(selected);
    if (outputs) els.configContent.append(outputs);
  };
  if (selected.type === "trigger") {
    els.configContent.append(renderTriggerConfig(selected));
    els.configContent.append(renderChatVariablesConfig());
    appendOutputs();
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type === "tool") {
    renderToolConfig(selected).forEach((section) => els.configContent.append(section));
    appendOutputs();
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type === "code") {
    els.configContent.append(renderCodeConfig(selected));
    appendOutputs();
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type === "if_else") {
    els.configContent.append(renderIfElseConfig(selected));
    appendOutputs();
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type === "variable_aggregator") {
    els.configContent.append(renderAggregatorConfig(selected));
    appendOutputs();
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type === "assigner") {
    els.configContent.append(renderAssignerConfig(selected));
    appendOutputs();
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type === "parameter_extractor") {
    renderParameterExtractorConfig(selected).forEach((section) => els.configContent.append(section));
    appendOutputs();
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type === "end") {
    els.configContent.append(renderEndConfig(selected));
    applyCollapsibleConfigGroups();
    return;
  }
  if (selected.type !== "agent") return;

  els.configContent.append(renderAgentInputMappings(selected));
  els.configContent.append(renderAgentStructuredOutput(selected));
  els.configContent.append(renderAgentTodoToggle(selected));
  els.configContent.append(renderAgentMemoryToggle(selected));
  els.configContent.append(renderModelConfigSection(selected));
  els.configContent.append(renderSkillBindings(selected));
  els.configContent.append(renderMCPBindings(selected));
  els.configContent.append(renderHITLToggle(selected));
  appendOutputs();
  applyCollapsibleConfigGroups();
}

// applyCollapsibleConfigGroups turns every config-group card in the inspector
// into a collapsible panel. The header becomes a toggle that hides the body,
// while interactive controls already in the header (e.g. the loop switch) keep
// working because their clicks are excluded from the toggle.
function applyCollapsibleConfigGroups() {
  const groups = els.configContent.querySelectorAll(".config-group");
  groups.forEach((group, index) => {
    const header = group.querySelector(".config-group-header");
    const body = group.querySelector(".config-group-body");
    if (!header || !body || header.dataset.collapsible === "true") return;

    const labelText = header.querySelector(".config-group-label")?.textContent?.trim();
    const key = labelText ? `label:${labelText}` : `index:${index}`;
    header.dataset.collapsible = "true";
    group.classList.add("is-collapsible");

    const chevron = document.createElement("button");
    chevron.type = "button";
    chevron.className = "config-group-toggle";
    chevron.setAttribute("aria-label", t("inspector.toggleSection"));
    chevron.innerHTML = `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    header.append(chevron);

    const applyState = () => {
      const collapsed = collapsedConfigGroups.has(key);
      group.classList.toggle("is-collapsed", collapsed);
      body.hidden = collapsed;
      header.setAttribute("aria-expanded", String(!collapsed));
    };
    applyState();

    header.addEventListener("click", (event) => {
      // Leave real controls (switches, inputs, action buttons like the
      // capability "+" picker) to their own handlers; the chevron toggles.
      if (event.target.closest("input, select, textarea, button, .switch") && !event.target.closest(".config-group-toggle")) {
        return;
      }
      if (collapsedConfigGroups.has(key)) {
        collapsedConfigGroups.delete(key);
      } else {
        collapsedConfigGroups.add(key);
      }
      applyState();
    });
  });
}

function renderTriggerConfig(node) {
  const section = document.createElement("section");
  section.className = "config-group trigger-config-group";
  const header = document.createElement("div");
  header.className = "config-group-header";
  header.innerHTML = `<div class="config-group-title"><div class="config-group-label"></div><div class="config-group-meta"></div></div>`;
  header.querySelector(".config-group-label").textContent = t("trigger.inputTitle");
  header.querySelector(".config-group-meta").textContent = t("trigger.inputHint");
  section.append(header);
  const body = document.createElement("div");
  body.className = "config-group-body trigger-config-body";
  const variable = document.createElement("div");
  variable.className = "field";
  variable.innerHTML = `<label for="triggerInputVariable">${t("trigger.variableLabel")}</label>`;
  const variableInput = document.createElement("input");
  variableInput.id = "triggerInputVariable";
  variableInput.value = node.config.input_variable || "#query";
  variableInput.placeholder = "#query";
  variableInput.addEventListener("input", () => {
    const value = variableInput.value.trim();
    node.config.input_variable = value || "#query";
    markDirty();
  });
  variable.append(variableInput);
  const type = document.createElement("div");
  type.className = "field";
  type.innerHTML = `<label for="triggerInputType">${t("trigger.typeLabel")}</label>`;
  const typeSelect = document.createElement("select");
  typeSelect.id = "triggerInputType";
  [["string", "trigger.type.string"], ["number", "trigger.type.number"], ["boolean", "trigger.type.boolean"], ["map", "trigger.type.map"], ["list", "trigger.type.list"]].forEach(([value, key]) => {
    typeSelect.append(new Option(t(key), value));
  });
  typeSelect.value = node.config.input_type || "string";
  typeSelect.addEventListener("change", () => { node.config.input_type = typeSelect.value; markDirty(); });
  type.append(typeSelect);
  body.append(variable, type);
  section.append(body);
  return section;
}

function renderChatVariablesConfig() {
  const { section, body } = renderConfigGroup("chatVars.title", "chatVars.hint");
  state.chatVariables ??= [];
  const list = document.createElement("div");
  list.className = "binding-list";
  const renderRows = () => {
    list.innerHTML = "";
    state.chatVariables.forEach((variable, index) => {
      const row = document.createElement("div");
      row.className = "binding-row";
      const name = document.createElement("input");
      name.placeholder = t("chatVars.namePlaceholder");
      name.value = variable.name ?? "";
      name.addEventListener("input", () => { variable.name = name.value.trim(); markDirty(); });
      const type = document.createElement("select");
      [["text", "chatVars.type.text"], ["number", "chatVars.type.number"], ["boolean", "chatVars.type.boolean"], ["any", "chatVars.type.any"]].forEach(([value, key]) => {
        type.append(new Option(t(key), value));
      });
      type.value = ["text", "number", "boolean", "any"].includes(variable.type) ? variable.type : "text";
      type.addEventListener("change", () => { variable.type = type.value; markDirty(); });
      const dflt = document.createElement("input");
      dflt.placeholder = t("chatVars.defaultPlaceholder");
      dflt.value = variable.default === undefined ? "" : (typeof variable.default === "string" ? variable.default : JSON.stringify(variable.default));
      dflt.addEventListener("input", () => {
        const raw = dflt.value.trim();
        if (!raw) { delete variable.default; } else { variable.default = parseRunInput(dflt.value); }
        markDirty();
      });
      const remove = document.createElement("button");
      remove.className = "icon-button compact";
      remove.type = "button";
      remove.textContent = "×";
      remove.title = t("chatVars.remove");
      remove.addEventListener("click", () => {
        state.chatVariables.splice(index, 1);
        markDirty();
        renderInspector();
      });
      row.append(name, type, dflt, remove);
      list.append(row);
    });
  };
  renderRows();
  const add = document.createElement("button");
  add.className = "button ghost compact-button";
  add.type = "button";
  add.textContent = t("chatVars.add");
  add.addEventListener("click", () => {
    state.chatVariables.push({ name: `chat_var_${state.chatVariables.length + 1}`, type: "text" });
    markDirty();
    renderInspector();
  });
  body.append(list, add);
  return section;
}

function renderModelConfigSection(node) {
  const section = document.createElement("section");
  section.className = "config-group model-config-group";
  const header = document.createElement("div");
  header.className = "config-group-header";
  const title = document.createElement("div");
  title.className = "config-group-title";
  const label = document.createElement("div");
  label.className = "config-group-label";
  const translatedTitle = t("inspector.modelConfig");
  label.textContent = translatedTitle === "inspector.modelConfig" ? t("model.model") : translatedTitle;
  const meta = document.createElement("div");
  meta.className = "config-group-meta";
  const providerLabel = listModelProviders().find((provider) => provider.id === node.config.provider)?.label ?? node.config.provider ?? t("model.unconfigured");
  const modelLabel = node.config.model_id || t("model.unconfigured");
  meta.textContent = `${providerLabel} · ${modelLabel}`;
  title.append(label, meta);
  header.append(title);
  section.append(header);

  const body = document.createElement("div");
  body.className = "config-group-body model-config-body";
  body.append(renderProviderField(node));
  const fields = providerFields(node.config.provider, node.config.model_id);
  if (fields.length === 0) {
    body.append(hint(t("model.catalogLoading"), "warning"));
  }
  for (const field of fields) {
    body.append(renderSchemaField(node, field));
  }
  // The system prompt is a core agent setting, not a provider-derived field, so
  // render it unconditionally even when the catalog has not loaded.
  body.append(renderSchemaField(node, SYSTEM_PROMPT_FIELD));
  section.append(body);
  return section;
}

function renderInputMappings(node, configKey = "input_mappings") {
  const wrapper = document.createElement("section");
  wrapper.className = "config-group mapping-editor";
  const header = document.createElement("div");
  header.className = "config-group-header";
  const title = document.createElement("div");
  title.className = "config-group-title";
  const label = document.createElement("div");
  label.className = "config-group-label";
  label.textContent = t("mapping.title");
  const meta = document.createElement("div");
  meta.className = "config-group-meta";
  const inputs = node.config[configKey] ??= [];
  meta.textContent = t("mapping.summary", { inputs: inputs.length });
  title.append(label, meta);
  header.append(title);
  wrapper.append(header);

  const body = document.createElement("div");
  body.className = "config-group-body mapping-editor-body";
  const block = document.createElement("div");
  block.className = "mapping-section";
  const sectionHeader = document.createElement("div");
  sectionHeader.className = "mapping-section-header";
  const sectionTitle = document.createElement("div");
  sectionTitle.innerHTML = `<strong></strong><span></span>`;
  sectionTitle.querySelector("strong").textContent = t("mapping.inputs");
  sectionTitle.querySelector("span").textContent = t("mapping.inputHint");
  const add = document.createElement("button");
  add.type = "button";
  add.className = "icon-button compact mapping-add-button";
  add.textContent = "+";
  add.title = t("mapping.addInput");
  add.addEventListener("click", () => {
    inputs.push({ name: `input${inputs.length + 1}`, source: "variable", selector: ["sys", "input"] });
    markDirty();
    renderInspector();
  });
  sectionHeader.append(sectionTitle, add);
  block.append(sectionHeader);

  const rows = document.createElement("div");
  rows.className = "mapping-row-list";
  inputs.forEach((mapping, index) => {
    const row = document.createElement("div");
    row.className = "mapping-row";
    const name = document.createElement("input");
    name.placeholder = t("mapping.namePlaceholder");
    name.value = mapping.name ?? "";
    name.addEventListener("input", () => { mapping.name = name.value; markDirty(); });
    row.append(name);
    const source = document.createElement("select");
    ["variable", "constant"].forEach((value) => {
      const option = new Option(t(`mapping.source.${value}`), value);
      source.append(option);
    });
    source.value = mapping.source || "variable";
    source.addEventListener("change", () => { mapping.source = source.value; markDirty(); renderInspector(); });
    row.append(source);
    if (source.value === "constant") {
      const value = document.createElement("input");
      value.placeholder = t("mapping.constantPlaceholder");
      value.value = mapping.value ?? "";
      value.addEventListener("input", () => { mapping.value = value.value; markDirty(); });
      row.append(value);
    } else {
      const selector = mapping.selector ?? ["sys", "input"];
      row.append(createSelectorInput(node, selector, (next) => { mapping.selector = next; markDirty(); }));
    }
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "icon-button compact mapping-remove-button";
    remove.textContent = "×";
    remove.title = t("mapping.removeInput");
    remove.addEventListener("click", () => { inputs.splice(index, 1); markDirty(); renderInspector(); });
    row.append(remove);
    rows.append(row);
  });
  if (!inputs.length) rows.append(hint(t("mapping.noInputs")));
  block.append(rows);
  body.append(block);
  wrapper.append(body);
  return wrapper;
}

function renderAgentInputMappings(node) {
  return renderInputMappings(node, "input_mappings");
}

function renderToolConfig(node) {
  const sections = [];
  const { section, body } = renderConfigGroup("tool.title", "tool.hint");
  const skills = listSkills();

  const skillField = document.createElement("div");
  skillField.className = "field";
  skillField.innerHTML = `<label>${t("tool.skill")}</label>`;
  const skillSelect = document.createElement("select");
  for (const skill of skills) skillSelect.append(new Option(skill.label, skill.id));
  skillSelect.value = node.config.skill_id ?? "";
  skillSelect.addEventListener("change", () => {
    node.config.skill_id = skillSelect.value;
    node.config.tool_name = skills.find((item) => item.id === skillSelect.value)?.tools?.[0]?.id ?? "";
    markDirty();
    renderInspector();
  });
  skillField.append(skillSelect);

  const selectedSkill = skills.find((skill) => skill.id === node.config.skill_id);
  const toolField = document.createElement("div");
  toolField.className = "field";
  toolField.innerHTML = `<label>${t("tool.tool")}</label>`;
  const toolSelect = document.createElement("select");
  for (const tool of selectedSkill?.tools ?? []) toolSelect.append(new Option(tool.label, tool.id));
  toolSelect.value = node.config.tool_name ?? "";
  toolSelect.addEventListener("change", () => {
    node.config.tool_name = toolSelect.value;
    markDirty();
    renderNodes();
  });
  toolField.append(toolSelect);
  if (!skills.length) toolField.append(hint(t("inspector.skillsEmpty"), "warning"));

  body.append(skillField, toolField);
  sections.push(section, renderInputMappings(node, "inputs"));

  const timeoutGroup = document.createElement("section");
  timeoutGroup.className = "config-group";
  const timeoutBody = document.createElement("div");
  timeoutBody.className = "config-group-body";
  timeoutBody.append(renderNumberConfigField(node, "timeout_ms", t("tool.timeout"), 1, 120000));
  timeoutGroup.append(timeoutBody);
  sections.push(timeoutGroup);
  return sections;
}

const STRUCTURED_OUTPUT_VALUE_TYPES = ["string", "number", "boolean", "list", "map", "any", "null"];

// renderAgentStructuredOutput renders the additive structured_output toggle
// and a recursive property-tree editor over node.config.structured_output.schema
// (ontofly's ValueSchema: map/list/any/null/boolean/number/string), mirroring
// portai's structured-output UX without introducing a second schema dialect.
function renderAgentStructuredOutput(node) {
  const { section, body } = renderConfigGroup("structuredOutput.title", "structuredOutput.hint");
  node.config.structured_output ??= { enabled: false, schema: { type: "map", properties: {} } };
  const structured = node.config.structured_output;
  structured.schema ??= { type: "map", properties: {} };
  structured.schema.properties ??= {};

  const toggleRow = document.createElement("label");
  toggleRow.className = "structured-output-toggle";
  const toggle = document.createElement("input");
  toggle.type = "checkbox";
  toggle.checked = Boolean(structured.enabled);
  toggle.addEventListener("change", () => {
    structured.enabled = toggle.checked;
    markDirty();
    renderInspector();
  });
  const toggleText = document.createElement("span");
  toggleText.textContent = t("structuredOutput.enable");
  toggleRow.append(toggle, toggleText);
  body.append(toggleRow);

  if (structured.enabled) {
    if (Object.keys(structured.schema.properties).length === 0) {
      body.append(hint(t("structuredOutput.noProperties")));
    }
    body.append(renderStructuredOutputProperties(structured.schema.properties, 0));
  }

  return section;
}

function renderStructuredOutputProperties(properties, depth) {
  const wrapper = document.createElement("div");
  wrapper.className = "structured-output-property-list";
  if (depth > 4) {
    wrapper.append(hint(t("structuredOutput.maxDepth"), "warning"));
    return wrapper;
  }
  for (const [name, schema] of Object.entries(properties)) {
    wrapper.append(renderStructuredOutputPropertyRow(properties, name, schema, depth));
  }
  const add = document.createElement("button");
  add.type = "button";
  add.className = "button ghost compact-button";
  add.textContent = t("structuredOutput.addProperty");
  add.addEventListener("click", () => {
    let index = Object.keys(properties).length + 1;
    let name = `property_${index}`;
    while (Object.prototype.hasOwnProperty.call(properties, name)) {
      index += 1;
      name = `property_${index}`;
    }
    properties[name] = { type: "string" };
    markDirty();
    renderInspector();
  });
  wrapper.append(add);
  return wrapper;
}

function renderStructuredOutputPropertyRow(properties, name, schema, depth) {
  const card = document.createElement("div");
  card.className = "structured-output-property-row";
  const top = document.createElement("div");
  top.className = "binding-row";

  const nameInput = document.createElement("input");
  nameInput.placeholder = t("structuredOutput.namePlaceholder");
  nameInput.value = name;
  nameInput.addEventListener("change", () => {
    const nextName = nameInput.value.trim();
    if (!nextName || nextName === name || Object.prototype.hasOwnProperty.call(properties, nextName)) {
      nameInput.value = name;
      return;
    }
    const renamed = {};
    for (const [key, value] of Object.entries(properties)) renamed[key === name ? nextName : key] = value;
    for (const key of Object.keys(properties)) delete properties[key];
    Object.assign(properties, renamed);
    markDirty();
    renderInspector();
  });

  const typeSelect = document.createElement("select");
  STRUCTURED_OUTPUT_VALUE_TYPES.forEach((value) => {
    typeSelect.append(new Option(t(`structuredOutput.type.${value}`), value));
  });
  typeSelect.value = schema.type ?? "string";
  typeSelect.addEventListener("change", () => {
    const nextType = typeSelect.value;
    if (nextType === "map") properties[name] = { type: "map", properties: schema.properties ?? {} };
    else if (nextType === "list") properties[name] = { type: "list", items: schema.items ?? { type: "string" } };
    else properties[name] = { type: nextType };
    markDirty();
    renderInspector();
  });

  const remove = document.createElement("button");
  remove.type = "button";
  remove.className = "icon-button compact";
  remove.textContent = "×";
  remove.title = t("structuredOutput.removeProperty");
  remove.addEventListener("click", () => {
    delete properties[name];
    markDirty();
    renderInspector();
  });

  top.append(nameInput, typeSelect, remove);
  card.append(top);

  if (schema.type === "map") {
    schema.properties ??= {};
    const nested = document.createElement("div");
    nested.className = "structured-output-nested";
    nested.append(renderStructuredOutputProperties(schema.properties, depth + 1));
    card.append(nested);
  } else if (schema.type === "list") {
    schema.items ??= { type: "string" };
    const nested = document.createElement("div");
    nested.className = "structured-output-nested";
    nested.append(renderStructuredOutputItemEditor(schema, depth + 1));
    card.append(nested);
  }

  return card;
}

function renderStructuredOutputItemEditor(schema, depth) {
  const wrapper = document.createElement("div");
  wrapper.className = "structured-output-item-editor";
  if (depth > 4) {
    wrapper.append(hint(t("structuredOutput.maxDepth"), "warning"));
    return wrapper;
  }
  const row = document.createElement("div");
  row.className = "binding-row";
  const label = document.createElement("span");
  label.className = "structured-output-item-label";
  label.textContent = t("structuredOutput.itemsLabel");
  const typeSelect = document.createElement("select");
  STRUCTURED_OUTPUT_VALUE_TYPES.forEach((value) => {
    typeSelect.append(new Option(t(`structuredOutput.type.${value}`), value));
  });
  typeSelect.value = schema.items?.type ?? "string";
  typeSelect.addEventListener("change", () => {
    const nextType = typeSelect.value;
    if (nextType === "map") schema.items = { type: "map", properties: schema.items?.properties ?? {} };
    else if (nextType === "list") schema.items = { type: "list", items: schema.items?.items ?? { type: "string" } };
    else schema.items = { type: nextType };
    markDirty();
    renderInspector();
  });
  row.append(label, typeSelect);
  wrapper.append(row);
  if (schema.items?.type === "map") {
    schema.items.properties ??= {};
    wrapper.append(renderStructuredOutputProperties(schema.items.properties, depth + 1));
  } else if (schema.items?.type === "list") {
    wrapper.append(renderStructuredOutputItemEditor(schema.items, depth + 1));
  }
  return wrapper;
}

function renderNodeLastRun(node, record) {
  const fragment = document.createDocumentFragment();

  const summary = document.createElement("div");
  summary.className = `node-run-summary ${record.status}`;
  summary.innerHTML = `
    <div class="run-summary-item">
      <span>${t("run.status")}</span>
      <strong class="run-status-value"><i></i></strong>
    </div>
    <div class="run-summary-item">
      <span>${t("run.duration")}</span>
      <strong></strong>
    </div>
    <div class="run-summary-item">
      <span>${t("run.startedAt")}</span>
      <strong></strong>
    </div>
  `;
  const values = summary.querySelectorAll("strong");
  values[0].append(document.createTextNode(statusLabel(record.status)));
  values[1].textContent = formatDuration(record.durationMs);
  values[2].textContent = formatRunTime(record.startedAt);
  fragment.append(summary);

  if (record.error) {
    const error = document.createElement("div");
    error.className = "node-run-error";
    error.innerHTML = `<strong>${t("run.error")}</strong><p></p>`;
    error.querySelector("p").textContent = record.error;
    fragment.append(error);
  }

  const processSection = document.createElement("section");
  processSection.className = "node-run-section";
  processSection.innerHTML = `
    <div class="node-run-section-title">
      <span>${t("run.process")}</span>
      <small></small>
    </div>
    <div class="invocation-list"></div>
  `;
  const invocations = Array.isArray(record.process) ? record.process : [];
  const structuredProcess = record.process && typeof record.process === "object" && !Array.isArray(record.process)
    ? record.process
    : null;
  const processItems = invocations.length ? invocations : structuredProcess ? [] : record.events;
  processSection.querySelector("small").textContent = invocations.length
    ? t("run.invocations", { count: invocations.length })
    : structuredProcess
      ? t("run.processData")
      : t("run.nodeEvents", { count: processItems.length });
  const invocationList = processSection.querySelector(".invocation-list");
  if (structuredProcess) {
    invocationList.append(renderRunDataBlock(t("run.processData"), structuredProcess));
  } else {
    processItems.forEach((item, index) => {
      invocationList.append(
        invocations.length ? renderInvocationItem(item, index) : renderNodeEventStep(item, index, processItems.length),
      );
    });
  }
  fragment.append(processSection);

  const ioSection = document.createElement("section");
  ioSection.className = "node-run-section node-run-io";
  ioSection.innerHTML = `<div class="node-run-section-title"><span>${t("run.inputOutput")}</span></div>`;
  ioSection.append(renderRunDataBlock(t("run.input"), record.input), renderRunDataBlock(t("run.output"), record.output));
  fragment.append(ioSection);

  const outputTodos = record.output && typeof record.output === "object" && !Array.isArray(record.output)
    ? record.output.todos
    : null;
  const lastRunTodos = Array.isArray(record.todos) && record.todos.length ? record.todos
    : Array.isArray(outputTodos) && outputTodos.length ? outputTodos : null;
  if (lastRunTodos) {
    const todoSection = document.createElement("section");
    todoSection.className = "node-run-section node-run-todos";
    todoSection.innerHTML = `<div class="node-run-section-title"><span>${t("todo.title")}</span></div>`;
    todoSection.append(buildTodoPanel(lastRunTodos, todoPanelLabels()));
    fragment.append(todoSection);
  }

  const metadata = document.createElement("section");
  metadata.className = "node-run-section run-metadata";
  metadata.innerHTML = `
    <div class="node-run-section-title"><span>${t("run.metadata")}</span></div>
    <dl>
      <div><dt>Run ID</dt><dd></dd></div>
      <div><dt>Node ID</dt><dd></dd></div>
      <div><dt>${t("run.nodeType")}</dt><dd></dd></div>
      <div><dt>${t("run.eventSource")}</dt><dd></dd></div>
    </dl>
  `;
  const metadataValues = metadata.querySelectorAll("dd");
  metadataValues[0].textContent = record.runId;
  metadataValues[1].textContent = node.id;
  metadataValues[2].textContent = NODE_DEFS[node.type].label;
  metadataValues[3].textContent = record.source === "local-simulation"
    ? t("common.local")
    : record.source === "client-error"
      ? t("common.notExecuted")
      : t("common.backendSSE");
  fragment.append(metadata);

  return fragment;
}

function renderInvocationItem(invocation, index) {
  const item = document.createElement("details");
  item.className = `invocation-item ${normalizeStatus(invocation.status)}`;
  if (index === 0) item.open = true;
  const kind = invocation.kind === "llm" ? t("run.kindLLM") : invocation.kind === "mcp" ? t("run.kindMCP") : t("run.kindSkill");
  item.innerHTML = `
    <summary>
      <span class="invocation-index"></span>
      <span class="invocation-main"><strong></strong><small></small></span>
      <span class="invocation-duration"></span>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m8 10 4 4 4-4"></path></svg>
    </summary>
    <div class="invocation-body"></div>
  `;
  item.querySelector(".invocation-index").textContent = String(index + 1).padStart(2, "0");
  item.querySelector(".invocation-main strong").textContent = invocation.name || kind;
  item.querySelector(".invocation-main small").textContent = t("run.invocationMeta", {
    kind,
    round: invocation.round ?? 1,
    status: statusLabel(normalizeStatus(invocation.status)),
  });
  item.querySelector(".invocation-duration").textContent = formatDuration(invocation.duration_ms ?? invocation.durationMs);
  const body = item.querySelector(".invocation-body");
  body.append(renderRunDataBlock(t("run.arguments"), invocation.input), renderRunDataBlock(t("run.result"), invocation.output));
  if (invocation.error) {
    const error = document.createElement("p");
    error.className = "invocation-error";
    error.textContent = invocation.error;
    body.append(error);
  }
  return item;
}

function renderNodeEventStep(event, index, total) {
  const item = document.createElement("div");
  item.className = `node-event-step ${event.status}`;
  const label = event.status === "running"
    ? t("run.nodeStarted")
    : event.status === "success"
      ? t("run.nodeCompleted")
      : statusLabel(event.status);
  item.innerHTML = `
    <span class="event-step-dot"></span>
    <span class="event-step-copy"><strong></strong><small></small></span>
    <span class="event-step-duration"></span>
  `;
  item.querySelector("strong").textContent = label;
  item.querySelector("small").textContent = `${index + 1} / ${total} · ${formatRunTime(event.timestamp)}`;
  item.querySelector(".event-step-duration").textContent = formatDuration(event.duration_ms);
  return item;
}

function renderRunDataBlock(title, value) {
  const block = document.createElement("div");
  block.className = "run-data-block";
  block.innerHTML = `<div class="run-data-title"><span></span><button type="button">${t("common.copy")}</button></div><pre></pre>`;
  block.querySelector(".run-data-title span").textContent = title;
  const text = formatRunValue(value);
  block.querySelector("pre").textContent = text;
  block.querySelector("button").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(text);
      showToast(t("common.copied", { name: title }));
    } catch {
      showToast(t("common.copyFailed"), "error");
    }
  });
  return block;
}

function formatRunValue(value) {
  if (value === undefined || value === null || value === "") return "—";
  if (typeof value === "string") {
    try {
      return JSON.stringify(JSON.parse(value), null, 2);
    } catch {
      return value;
    }
  }
  return JSON.stringify(value, null, 2);
}

function formatDuration(value) {
  const duration = Number(value ?? 0);
  if (!Number.isFinite(duration)) return "—";
  if (duration >= 1000) return `${(duration / 1000).toFixed(2)} s`;
  return `${Math.max(0, Math.round(duration))} ms`;
}

function formatRunTime(value) {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return date.toLocaleTimeString(currentLocale(), { hour12: false, hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function renderNameField(node) {
  const wrapper = document.createElement("div");
  wrapper.className = "field";
  wrapper.innerHTML = `<label for="nodeName">${t("inspector.nodeName")}</label>`;
  const input = document.createElement("input");
  input.id = "nodeName";
  input.value = node.name;
  input.addEventListener("input", () => {
    node.name = input.value || NODE_DEFS[node.type].defaultName;
    markDirty();
    renderNodes();
    renderTimeline();
  });
  wrapper.append(input);
  return wrapper;
}

function renderEdgeEditor(node) {
  const wrapper = document.createElement("div");
  wrapper.className = "field edge-editor";
  wrapper.innerHTML = `<label>${t("edges.outgoing")}</label>`;
  const outgoing = state.edges.filter((edge) => edge.source === node.id);
  const list = document.createElement("div");
  list.className = "edge-editor-list";
  for (const edge of outgoing) {
    const target = state.nodes.find((candidate) => candidate.id === edge.target);
    const row = document.createElement("div");
    row.className = "edge-editor-row";
    const text = document.createElement("span");
    text.textContent = `${edge.sourceHandle ? `[${edge.sourceHandle}] ` : ""}→ ${target?.name ?? edge.target}`;
    const remove = document.createElement("button");
    remove.type = "button";
    remove.textContent = "×";
    remove.title = t("edges.remove");
    remove.addEventListener("click", () => {
      state.edges = state.edges.filter((candidate) => candidate !== edge);
      markDirty();
      render();
    });
    row.append(text, remove);
    list.append(row);
  }
  wrapper.append(list);

  const candidates = state.nodes.filter((candidate) => candidate.id !== node.id && candidate.type !== "trigger" && !outgoing.some((edge) => edge.target === candidate.id));
  if (candidates.length) {
    const addRow = document.createElement("div");
    addRow.className = "edge-add-row";
    const select = document.createElement("select");
    for (const candidate of candidates) {
      const option = document.createElement("option");
      option.value = candidate.id;
      option.textContent = candidate.name;
      select.append(option);
    }
    const add = document.createElement("button");
    add.className = "button ghost compact-button";
    add.type = "button";
    add.textContent = t("edges.connect");
    add.addEventListener("click", () => {
      const defaultHandle = node.type === "if_else" ? node.config.cases?.[0]?.id ?? node.config.else_case_id : "";
      state.edges.push({
        id: `edge-${Date.now().toString(36)}`,
        source: node.id,
        target: select.value,
        sourceHandle: defaultHandle,
      });
      markDirty();
      render();
    });
    addRow.append(select, add);
    wrapper.append(addRow);
  }
  if (!outgoing.length) wrapper.append(hint(t("edges.empty")));
  return wrapper;
}

function renderCodeConfig(node) {
  const fragment = document.createDocumentFragment();

  const language = document.createElement("div");
  language.className = "field";
  language.innerHTML = `<label>${t("code.language")}</label>`;
  const languageSelect = document.createElement("select");
  for (const value of ["javascript", "nodejs"]) {
    const option = document.createElement("option");
    option.value = value;
    option.textContent = value === "javascript" ? "JavaScript (Goja)" : "Node.js compatible";
    languageSelect.append(option);
  }
  languageSelect.value = node.config.language;
  languageSelect.addEventListener("change", () => updateNodeConfig(node, "language", languageSelect.value));
  language.append(languageSelect, hint(t("code.sandboxHint"), "warning"));
  fragment.append(language);

  const source = document.createElement("div");
  source.className = "field";
  source.innerHTML = `<label>${t("code.source")}</label>`;
  const editor = document.createElement("textarea");
  editor.className = "code-editor";
  editor.spellcheck = false;
  editor.value = node.config.code;
  editor.addEventListener("input", () => updateNodeConfig(node, "code", editor.value, false));
  source.append(editor, hint(t("code.contract")));
  fragment.append(source);

  const bindings = document.createElement("div");
  bindings.className = "field";
  bindings.innerHTML = `<div class="field-label-row"><label>${t("variables.inputBindings")}</label></div>`;
  const bindingList = document.createElement("div");
  bindingList.className = "binding-list";
  const renderBindings = () => {
    bindingList.innerHTML = "";
    for (const [index, binding] of (node.config.inputs ?? []).entries()) {
      const row = document.createElement("div");
      row.className = "binding-row";
      const name = document.createElement("input");
      name.placeholder = t("variables.namePlaceholder");
      name.value = binding.name;
      name.addEventListener("input", () => {
        binding.name = name.value.trim();
        markDirty();
      });
      const selector = createSelectorInput(node, binding.selector, (value) => {
        binding.selector = value;
        markDirty();
      });
      const remove = document.createElement("button");
      remove.className = "icon-button compact";
      remove.type = "button";
      remove.textContent = "×";
      remove.title = t("variables.removeBinding");
      remove.addEventListener("click", () => {
        node.config.inputs.splice(index, 1);
        markDirty();
        renderInspector();
      });
      row.append(name, selector, remove);
      bindingList.append(row);
    }
  };
  renderBindings();
  const addBinding = document.createElement("button");
  addBinding.className = "button ghost compact-button";
  addBinding.type = "button";
  addBinding.textContent = t("variables.addBinding");
  addBinding.addEventListener("click", () => {
    node.config.inputs.push({ name: `input_${node.config.inputs.length + 1}`, selector: ["sys", "input"] });
    markDirty();
    renderInspector();
  });
  bindings.append(bindingList, addBinding, hint(t("variables.bindingHint")));
  fragment.append(bindings);

  fragment.append(
    renderJSONConfigField(node, "outputs", t("code.outputs"), t("code.outputsHint")),
    renderNumberConfigField(node, "timeout_ms", t("code.timeout"), 1, 30000),
  );
  return fragment;
}

function renderConfigGroup(labelKey, metaKey) {
  const section = document.createElement("section");
  section.className = "config-group";
  const header = document.createElement("div");
  header.className = "config-group-header";
  header.innerHTML = `<div class="config-group-title"><div class="config-group-label"></div><div class="config-group-meta"></div></div>`;
  header.querySelector(".config-group-label").textContent = t(labelKey);
  header.querySelector(".config-group-meta").textContent = t(metaKey);
  section.append(header);
  const body = document.createElement("div");
  body.className = "config-group-body";
  section.append(body);
  return { section, body };
}

// renderNodeOutputs shows the read-only variables a node exposes downstream,
// covering both explicit (code outputs, agent mappings) and implicit outputs
// (agent text, if_else result, aggregator output, assigner assigned_count) so
// every producible variable is visible in the node's own inspector.
function renderNodeOutputs(node) {
  const outputs = nodeOutputSuggestions(node);
  if (outputs.length === 0) return null;
  const { section, body } = renderConfigGroup("outputs.title", "outputs.hint");
  const list = document.createElement("div");
  list.className = "output-var-list";
  for (const output of outputs) {
    const reference = formatSelector(output.selector);
    const row = document.createElement("div");
    row.className = "output-var-row";
    const name = document.createElement("code");
    name.className = "output-var-ref";
    name.textContent = reference;
    const type = document.createElement("span");
    type.className = "output-var-type";
    type.textContent = output.type ?? "any";
    const copy = document.createElement("button");
    copy.type = "button";
    copy.className = "icon-button compact output-var-copy";
    copy.title = t("outputs.copy");
    copy.textContent = "⧉";
    copy.addEventListener("click", () => {
      navigator.clipboard?.writeText(reference).then(
        () => showToast(t("outputs.copied", { ref: reference })),
        () => {},
      );
    });
    row.append(name, type, copy);
    list.append(row);
  }
  body.append(list);
  return section;
}

function renderAggregatorConfig(node) {
  const { section, body } = renderConfigGroup("aggregator.title", "aggregator.hint");
  node.config.variables ??= [];
  const list = document.createElement("div");
  list.className = "binding-list";
  const renderRows = () => {
    list.innerHTML = "";
    node.config.variables.forEach((selector, index) => {
      const row = document.createElement("div");
      row.className = "binding-row";
      const picker = createSelectorInput(node, selector, (value) => {
        node.config.variables[index] = value;
        markDirty();
      });
      const remove = document.createElement("button");
      remove.className = "icon-button compact";
      remove.type = "button";
      remove.textContent = "×";
      remove.title = t("aggregator.removeVariable");
      remove.addEventListener("click", () => {
        node.config.variables.splice(index, 1);
        markDirty();
        renderInspector();
      });
      row.append(picker, remove);
      list.append(row);
    });
  };
  renderRows();
  const add = document.createElement("button");
  add.className = "button ghost compact-button";
  add.type = "button";
  add.textContent = t("aggregator.addVariable");
  add.addEventListener("click", () => {
    node.config.variables.push(["sys", "input"]);
    markDirty();
    renderInspector();
  });
  body.append(list, add, hint(t("aggregator.orderHint")));
  return section;
}

function renderEndConfig(node) {
  const { section, body } = renderConfigGroup("end.outputsTitle", "end.outputsHint");
  node.config.outputs ??= [];
  const list = document.createElement("div");
  list.className = "binding-list";
  const renderRows = () => {
    list.innerHTML = "";
    node.config.outputs.forEach((output, index) => {
      const row = document.createElement("div");
      row.className = "binding-row";
      const name = document.createElement("input");
      name.placeholder = t("end.outputNamePlaceholder");
      name.value = output.name ?? "";
      name.addEventListener("input", () => {
        output.name = name.value.trim();
        markDirty();
      });
      const picker = createSelectorInput(node, output.selector, (value) => {
        output.selector = value;
        markDirty();
      });
      const remove = document.createElement("button");
      remove.className = "icon-button compact";
      remove.type = "button";
      remove.textContent = "×";
      remove.title = t("end.removeOutput");
      remove.addEventListener("click", () => {
        node.config.outputs.splice(index, 1);
        markDirty();
        renderInspector();
      });
      row.append(name, picker, remove);
      list.append(row);
    });
  };
  renderRows();
  const add = document.createElement("button");
  add.className = "button ghost compact-button";
  add.type = "button";
  add.textContent = t("end.addOutput");
  add.addEventListener("click", () => {
    node.config.outputs.push({ name: `output_${node.config.outputs.length + 1}`, selector: ["sys", "input"] });
    markDirty();
    renderInspector();
  });
  body.append(list, add, hint(t("end.passthroughHint")));

  // Chat output content: display preferences for the debug chat window. The
  // End node owns the chat surface, so think/todolist opt-ins live here and
  // serialize into end_config.chat_display only when checked.
  node.config.chat_display ??= { think: false, todolist: false };
  const chatDisplay = node.config.chat_display;
  const chatOptions = document.createElement("div");
  chatOptions.className = "chat-display-options";
  const chatLabel = document.createElement("div");
  chatLabel.className = "chat-display-label";
  chatLabel.textContent = t("end.chatDisplay");
  chatOptions.append(chatLabel);
  for (const key of ["think", "todolist"]) {
    const row = document.createElement("label");
    row.className = "structured-output-toggle";
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    checkbox.checked = Boolean(chatDisplay[key]);
    checkbox.addEventListener("change", () => {
      chatDisplay[key] = checkbox.checked;
      markDirty();
    });
    const text = document.createElement("span");
    text.textContent = t(`end.chatDisplay.${key}`);
    row.append(checkbox, text);
    chatOptions.append(row);
  }
  body.append(chatOptions);
  return section;
}

// renderParameterExtractorConfig returns [model section, extract section]. The
// model section reuses the provider picker; the extract section holds the
// instruction, query selector, and the declared parameter list.
function renderParameterExtractorConfig(node) {
  const sections = [];

  // Model section (provider + model + temperature), self-contained so it does
  // not pull in the agent-only system prompt field.
  const model = renderConfigGroup("paramExtr.modelTitle", "paramExtr.modelHint");
  model.body.append(renderProviderField(node));
  const modelFields = providerFields(node.config.provider, node.config.model_id);
  if (modelFields.length === 0) {
    model.body.append(hint(t("model.catalogLoading"), "warning"));
  }
  for (const field of modelFields) {
    model.body.append(renderSchemaField(node, field));
  }
  sections.push(model.section);

  // Extract section.
  const { section, body } = renderConfigGroup("paramExtr.title", "paramExtr.hint");

  const instruction = document.createElement("div");
  instruction.className = "field";
  instruction.innerHTML = `<label>${t("paramExtr.instruction")}</label>`;
  const instructionInput = document.createElement("textarea");
  instructionInput.rows = 3;
  instructionInput.value = node.config.instruction ?? "";
  instructionInput.placeholder = t("paramExtr.instructionPlaceholder");
  instructionInput.addEventListener("input", () => { node.config.instruction = instructionInput.value; markDirty(); });
  instruction.append(instructionInput);
  body.append(instruction);

  const query = document.createElement("div");
  query.className = "field";
  query.innerHTML = `<label>${t("paramExtr.query")}</label>`;
  node.config.query_selector ??= ["sys", "input"];
  query.append(createSelectorInput(node, node.config.query_selector, (value) => {
    node.config.query_selector = value;
    markDirty();
  }));
  body.append(query);

  node.config.parameters ??= [];
  const paramsLabel = document.createElement("div");
  paramsLabel.className = "field-label-row";
  paramsLabel.innerHTML = `<label>${t("paramExtr.params")}</label>`;
  body.append(paramsLabel);

  const list = document.createElement("div");
  list.className = "binding-list";
  const renderRows = () => {
    list.innerHTML = "";
    node.config.parameters.forEach((param, index) => {
      const card = document.createElement("div");
      card.className = "param-extract-row";

      const top = document.createElement("div");
      top.className = "binding-row";
      const name = document.createElement("input");
      name.placeholder = t("paramExtr.namePlaceholder");
      name.value = param.name ?? "";
      name.addEventListener("input", () => { param.name = name.value.trim(); markDirty(); });
      const type = document.createElement("select");
      ["string", "number", "boolean", "array", "object"].forEach((value) => {
        type.append(new Option(t(`paramExtr.type.${value}`), value));
      });
      type.value = param.type ?? "string";
      type.addEventListener("change", () => { param.type = type.value; markDirty(); });
      const remove = document.createElement("button");
      remove.className = "icon-button compact";
      remove.type = "button";
      remove.textContent = "×";
      remove.title = t("paramExtr.removeParam");
      remove.addEventListener("click", () => {
        node.config.parameters.splice(index, 1);
        markDirty();
        renderInspector();
      });
      top.append(name, type, remove);

      const desc = document.createElement("textarea");
      desc.rows = 2;
      desc.className = "param-extract-desc";
      desc.placeholder = t("paramExtr.descriptionPlaceholder");
      desc.value = param.description ?? "";
      desc.addEventListener("input", () => { param.description = desc.value; markDirty(); });

      const requiredRow = document.createElement("label");
      requiredRow.className = "param-extract-required";
      const required = document.createElement("input");
      required.type = "checkbox";
      required.checked = Boolean(param.required);
      required.addEventListener("change", () => { param.required = required.checked; markDirty(); });
      const requiredText = document.createElement("span");
      requiredText.textContent = t("paramExtr.required");
      requiredRow.append(required, requiredText);

      const enumInput = document.createElement("input");
      enumInput.className = "param-extract-enum";
      enumInput.placeholder = t("paramExtr.enumPlaceholder");
      enumInput.value = Array.isArray(param.enum) ? param.enum.join(", ") : "";
      enumInput.addEventListener("input", () => {
        const values = enumInput.value.split(",").map((v) => v.trim()).filter(Boolean);
        if (values.length) param.enum = values; else delete param.enum;
        markDirty();
      });

      card.append(top, desc, requiredRow, enumInput);
      list.append(card);
    });
  };
  renderRows();
  const add = document.createElement("button");
  add.className = "button ghost compact-button";
  add.type = "button";
  add.textContent = t("paramExtr.addParam");
  add.addEventListener("click", () => {
    node.config.parameters.push({ name: `param_${node.config.parameters.length + 1}`, type: "string", required: false, description: "" });
    markDirty();
    renderInspector();
  });
  body.append(list, add);
  sections.push(section);

  return sections;
}

function renderAssignerConfig(node) {
  const { section, body } = renderConfigGroup("assigner.title", "assigner.hint");
  node.config.assignments ??= [];
  const declared = (state.chatVariables ?? []).map((variable) => variable.name).filter(Boolean);

  if (declared.length === 0) {
    body.append(hint(t("assigner.noChatVars")));
    return section;
  }

  const list = document.createElement("div");
  list.className = "binding-list";
  const renderRows = () => {
    list.innerHTML = "";
    node.config.assignments.forEach((assignment, index) => {
      const row = document.createElement("div");
      row.className = "binding-row";
      const target = document.createElement("select");
      for (const name of declared) target.append(new Option(name, name));
      target.value = declared.includes(assignment.variable) ? assignment.variable : declared[0];
      if (assignment.variable !== target.value) {
        assignment.variable = target.value;
      }
      target.addEventListener("change", () => {
        assignment.variable = target.value;
        markDirty();
      });
      const picker = createSelectorInput(node, assignment.selector, (value) => {
        assignment.selector = value;
        markDirty();
      });
      const remove = document.createElement("button");
      remove.className = "icon-button compact";
      remove.type = "button";
      remove.textContent = "×";
      remove.title = t("assigner.removeAssignment");
      remove.addEventListener("click", () => {
        node.config.assignments.splice(index, 1);
        markDirty();
        renderInspector();
      });
      row.append(target, picker, remove);
      list.append(row);
    });
  };
  renderRows();
  const add = document.createElement("button");
  add.className = "button ghost compact-button";
  add.type = "button";
  add.textContent = t("assigner.addAssignment");
  add.addEventListener("click", () => {
    node.config.assignments.push({ variable: declared[0], selector: ["sys", "input"] });
    markDirty();
    renderInspector();
  });
  body.append(list, add);
  return section;
}

function renderIfElseConfig(node) {
  const fragment = document.createDocumentFragment();
  fragment.append(renderIfElseEditor({
    node,
    nodes: state.nodes,
    edges: state.edges,
    t,
    createSelectorInput,
    onDirty: markDirty,
    onRender: render,
    onInspectorRender: renderInspector,
    onEdgesChanged: renderEdges,
  }));
  fragment.append(renderLoopExitConfig(node));
  return fragment;
}

function renderLoopExitConfig(node) {
  const section = document.createElement("section");
  section.className = "config-group loop-exit-config";
  const header = document.createElement("div");
  header.className = "config-group-header";
  header.innerHTML = `<div class="config-group-title"><div class="config-group-label"></div><div class="config-group-meta"></div></div><label class="switch"><input type="checkbox"><span></span></label>`;
  header.querySelector(".config-group-label").textContent = t("loop.title");
  header.querySelector(".config-group-meta").textContent = t("loop.hint");
  const enabled = header.querySelector("input");
  enabled.checked = Boolean(node.config.loop?.enabled);
  enabled.addEventListener("change", () => {
    node.config.loop.enabled = enabled.checked;
    markDirty();
    renderInspector();
  });
  section.append(header);
  if (!enabled.checked) return section;
  const body = document.createElement("div");
  body.className = "config-group-body split-fields";
  const branch = document.createElement("div");
  branch.innerHTML = `<label>${t("loop.continueBranch")}</label>`;
  const branchSelect = document.createElement("select");
  const handles = [...(node.config.cases ?? []).map((item) => item.id), node.config.else_case_id || "else"];
  for (const handle of handles) branchSelect.append(new Option(handle, handle));
  branchSelect.value = node.config.loop.continue_case_id || handles[0] || "";
  branchSelect.addEventListener("change", () => { node.config.loop.continue_case_id = branchSelect.value; markDirty(); });
  branch.append(branchSelect);
  const maximum = document.createElement("div");
  maximum.innerHTML = `<label>${t("loop.maxIterations")}</label>`;
  const input = document.createElement("input");
  input.type = "number";
  input.min = "1";
  input.max = "100";
  input.value = node.config.loop.max_iterations || 10;
  input.addEventListener("change", () => { node.config.loop.max_iterations = Number(input.value); markDirty(); });
  maximum.append(input);
  body.append(branch, maximum);
  section.append(body);
  return section;
}

function renderSelectorConfigField(node, key, label, helpText) {
  const wrapper = document.createElement("div");
  wrapper.className = "field";
  wrapper.innerHTML = `<label>${label}</label>`;
  wrapper.append(createSelectorInput(node, node.config[key], (value) => updateNodeConfig(node, key, value, false)));
  if (helpText) wrapper.append(hint(helpText));
  return wrapper;
}

function createSelectorInput(node, selector, onChange) {
  return renderVariablePicker({ node, nodes: state.nodes, edges: state.edges, selector, onChange, t, chatVariables: state.chatVariables });
}

function renderJSONConfigField(node, key, label, helpText, className = "") {
  const wrapper = document.createElement("div");
  wrapper.className = "field";
  wrapper.innerHTML = `<label>${label}</label>`;
  const textarea = document.createElement("textarea");
  textarea.className = `json-config-editor ${className}`.trim();
  textarea.spellcheck = false;
  textarea.value = JSON.stringify(node.config[key], null, 2);
  const commit = () => {
    try {
      const value = JSON.parse(textarea.value);
      textarea.setCustomValidity("");
      updateNodeConfig(node, key, value, false);
    } catch {
      textarea.setCustomValidity(t("validation.invalidJSON"));
    }
  };
  textarea.addEventListener("change", commit);
  textarea.addEventListener("blur", commit);
  wrapper.append(textarea);
  if (helpText) wrapper.append(hint(helpText));
  return wrapper;
}

function renderNumberConfigField(node, key, label, minimum, maximum) {
  const wrapper = document.createElement("div");
  wrapper.className = "field";
  wrapper.innerHTML = `<label>${label}</label>`;
  const input = document.createElement("input");
  input.type = "number";
  input.min = String(minimum);
  input.max = String(maximum);
  input.value = node.config[key];
  input.addEventListener("change", () => {
    const value = clamp(Number(input.value), minimum, maximum);
    input.value = String(value);
    updateNodeConfig(node, key, value, false);
  });
  wrapper.append(input);
  return wrapper;
}

function updateNodeConfig(node, key, value, rerenderNodes = true) {
  if (workflowEditingLocked()) return;
  node.config[key] = value;
  markDirty();
  if (rerenderNodes) renderNodes();
}

function renderProviderField(node) {
  const wrapper = document.createElement("div");
  wrapper.className = "field";
  wrapper.innerHTML = `<label for="providerField">${t("inspector.provider")}</label>`;
  const select = document.createElement("select");
  select.id = "providerField";
  const providers = listModelProviders();
  for (const provider of providers) {
    const option = document.createElement("option");
    option.value = provider.id;
    option.textContent = provider.label;
    select.append(option);
  }
  if (providers.length === 0 && node.config.provider) {
    const option = document.createElement("option");
    option.value = node.config.provider;
    option.textContent = node.config.provider;
    select.append(option);
  }
  select.disabled = providers.length === 0;
  select.value = node.config.provider ?? defaultProviderID();
  select.addEventListener("change", () => {
    node.config.provider = select.value;
    applyProviderDefaults(node);
    markDirty();
    render();
  });
  wrapper.append(select);
  const providerStatus = modelProviderStatus[node.config.provider];
  if (providerStatus) {
    const providerLabel = providerStatus.label;
    if (providerStatus?.model_source === "vendor_api") {
      wrapper.append(hint(t("model.vendorDetected", { count: providerStatus.models?.length ?? 0, provider: providerLabel }), "success"));
    } else if (providerStatus?.configured && providerStatus?.discovery_error) {
      wrapper.append(hint(t("model.discoveryFailed", { provider: providerLabel }), "warning"));
    } else {
      wrapper.append(hint(t("model.referenceCatalog", { env: providerStatus.api_key_env }), "warning"));
    }
  } else {
    wrapper.append(hint(t("model.providerUnavailable"), "warning"));
  }
  return wrapper;
}

function renderSchemaField(node, field) {
  const wrapper = document.createElement("div");
  wrapper.className = "field";
  const id = `field-${field.key}`;
  const fieldLabel = field.labelKey ? t(field.labelKey) : field.label ?? field.key;
  wrapper.innerHTML = `<label for="${id}">${fieldLabel}</label>`;

  if (field.type === "select") {
    const select = document.createElement("select");
    select.id = id;
    for (const item of field.options) {
      const option = document.createElement("option");
      option.value = item;
      option.textContent = item;
      select.append(option);
    }
    select.value = node.config[field.key] ?? field.options[0];
    select.addEventListener("change", () => {
      updateAgentConfig(node, field.key, select.value);
      if (field.key === "model_id") {
        applyProviderDefaults(node);
        renderInspector();
      }
    });
    wrapper.append(select);
    return wrapper;
  }

  if (field.type === "textarea") {
    const textarea = document.createElement("textarea");
    textarea.id = id;
    textarea.placeholder = field.placeholderKey ? t(field.placeholderKey) : "";
    textarea.value = node.config[field.key] ?? "";
    if (field.key === "system_prompt") {
      const toolbar = document.createElement("div");
      toolbar.className = "field-toolbar";
      toolbar.append(renderVariableInserter({
        node, nodes: state.nodes, edges: state.edges, t, chatVariables: state.chatVariables,
        onInsert: (selector) => {
          const { text, cursor } = insertPlaceholderAtCursor(
            textarea.value, textarea.selectionStart, textarea.selectionEnd, selector,
          );
          textarea.value = text;
          updateAgentConfig(node, field.key, text);
          textarea.focus();
          textarea.setSelectionRange(cursor, cursor);
          syncHighlight();
        },
      }));
      wrapper.append(toolbar);
      // Wrap the textarea in a highlight overlay so {{selector.path}} tokens
      // stand out. The textarea keeps a transparent text fill and sits above a
      // backdrop that mirrors its content with the tokens marked.
      const editor = document.createElement("div");
      editor.className = "prompt-editor";
      const backdrop = document.createElement("div");
      backdrop.className = "prompt-editor-backdrop";
      backdrop.setAttribute("aria-hidden", "true");
      textarea.classList.add("prompt-editor-input");
      // Selectors this node can resolve at run time, used to flag unknown
      // placeholders. Only trust it once the catalog has loaded.
      const knownSelectors = hasUICatalog()
        ? new Set(variableSuggestions(state.nodes, node.id, state.edges).map((item) => formatSelector(item.selector)))
        : null;
      const syncHighlight = () => {
        backdrop.innerHTML = highlightPromptTokens(textarea.value, knownSelectors);
        backdrop.scrollTop = textarea.scrollTop;
        backdrop.scrollLeft = textarea.scrollLeft;
      };
      textarea.addEventListener("input", () => {
        updateAgentConfig(node, field.key, textarea.value);
        syncHighlight();
      });
      textarea.addEventListener("scroll", () => {
        backdrop.scrollTop = textarea.scrollTop;
        backdrop.scrollLeft = textarea.scrollLeft;
      });
      syncHighlight();
      editor.append(backdrop, textarea);
      wrapper.append(editor);
      return wrapper;
    }
    textarea.addEventListener("input", () => updateAgentConfig(node, field.key, textarea.value));
    wrapper.append(textarea);
    return wrapper;
  }

  if (field.type === "number") {
    const row = document.createElement("div");
    row.className = "field-row";
    const range = document.createElement("input");
    range.type = "range";
    range.min = field.min;
    range.max = field.max;
    range.step = field.step;
    const readValue = () => field.parameterKey ? (node.config.parameters?.[field.parameterKey] ?? field.default ?? field.min) : (node.config[field.key] ?? field.default ?? field.min);
    range.value = readValue();
    const number = document.createElement("input");
    number.type = "number";
    number.min = field.min;
    number.max = field.max;
    number.step = field.step;
    number.value = range.value;
    const sync = (value) => {
      const next = clamp(Number(value), field.min, field.max);
      range.value = String(next);
      number.value = String(next);
      updateAgentConfig(node, field.key, next, field.parameterKey);
    };
    range.addEventListener("input", () => sync(range.value));
    number.addEventListener("input", () => sync(number.value));
    row.append(range, number);
    wrapper.append(row);
    return wrapper;
  }

  return wrapper;
}

function renderSkillBindings(node) {
  return renderCapabilityBindings(node, {
    labelKey: "inspector.skills",
    configKey: "skill_ids",
    options: listSkills(),
    emptyKey: "inspector.skillsEmpty",
    emptyMetaKey: "inspector.skillsEmptyShort",
    addKey: "inspector.addSkill",
    removeKey: "inspector.removeSkill",
    pickerTitleKey: "inspector.selectSkill",
    selectedCountKey: "inspector.selectedSkillCount",
  });
}

function renderMCPBindings(node) {
  return renderCapabilityBindings(node, {
    labelKey: "inspector.mcpServers",
    configKey: "mcp_server_ids",
    mcp: true,
    options: listMCPServers(),
    emptyKey: "inspector.mcpEmpty",
    emptyMetaKey: "inspector.mcpEmptyShort",
    addKey: "inspector.addMcp",
    removeKey: "inspector.removeMcp",
    pickerTitleKey: "inspector.selectMcp",
    selectedCountKey: "inspector.selectedMcpCount",
    footerHintKey: "inspector.mcpHint",
    // Tool names and descriptions are listed per tool row below the server
    // description, so the summary line only needs the server detail itself.
    describe: (server) => server.detail,
  });
}

// renderCapabilityBindings renders skills / MCP servers as a collapsible
// config-group card, consistent with the other inspector sections: the header
// shows a selection summary and a "+" picker button, the body holds the added
// items (each removable) or a guided empty state.
function renderCapabilityBindings(node, opts) {
  const describe = opts.describe ?? ((item) => item.detail);
  const { section, body } = renderConfigGroup(opts.labelKey, opts.labelKey);
  const header = section.querySelector(".config-group-header");
  const meta = section.querySelector(".config-group-meta");

  const options = opts.options;
  const optionsByID = new Map(options.map((item) => [item.id, item]));
  const selectedIDs = (node.config[opts.configKey] ??= []).filter((id) => optionsByID.has(id));

  meta.textContent = !hasUICatalog()
    ? t("inspector.catalogUnavailable")
    : selectedIDs.length
      ? t(opts.selectedCountKey, { count: selectedIDs.length })
      : t(opts.emptyMetaKey);

  const commit = (next) => {
    node.config[opts.configKey] = next;
    markDirty();
    renderInspector();
  };

  if (hasUICatalog()) {
    const add = document.createElement("button");
    add.type = "button";
    add.className = "icon-button compact capability-header-add";
    add.title = t(opts.addKey);
    add.setAttribute("aria-label", t(opts.addKey));
    add.textContent = "+";
    add.addEventListener("click", () => {
      openCapabilityPicker({
        titleKey: opts.pickerTitleKey,
        options,
        selectedIDs,
        describe,
        emptyKey: opts.pickerEmptyKey ?? opts.emptyKey,
        countKey: opts.selectedCountKey,
        onConfirm: (next) => commit(next),
      });
    });
    header.append(add);
  }

  if (!hasUICatalog()) {
    body.append(hint(t("inspector.catalogUnavailable"), "warning"));
    return section;
  }

  if (selectedIDs.length === 0) {
    body.append(emptyState(t(opts.emptyKey)));
  } else {
    body.append(renderCapabilityList(selectedIDs, optionsByID, describe, opts.removeKey, (id) => {
      commit(selectedIDs.filter((value) => value !== id));
    }, opts.mcp));
  }

  if (opts.footerHintKey) body.append(hint(t(opts.footerHintKey)));
  return section;
}

// renderCapabilityList builds the vertical list of added capability cards.
// Each card reveals its delete button on hover; long lists scroll inside the
// card and show a bottom fade while more content sits below the fold.
// expandedCapabilityTools remembers which cards have their tool list unfolded
// so inspector re-renders don't collapse them.
const expandedCapabilityTools = new Set();

function renderCapabilityList(selectedIDs, optionsByID, describe, removeKey, onRemove, mcp = false) {
  const container = document.createElement("div");
  container.className = "capability-list-wrapper";
  const list = document.createElement("div");
  list.className = "capability-list";
  for (const id of selectedIDs) {
    const item = optionsByID.get(id);
    if (!item) continue;
    const row = document.createElement("div");
    row.className = "capability-row";
    const text = document.createElement("span");
    text.className = "capability-text";
    text.innerHTML = `<strong></strong><small></small>`;
    text.querySelector("strong").textContent = item.label;
    text.querySelector("small").textContent = describe(item);
    if (Array.isArray(item.tools) && item.tools.length > 0) {
      const tools = document.createElement("div");
      tools.className = "capability-tools";
      tools.hidden = !expandedCapabilityTools.has(id);
      for (const tool of item.tools) {
        const toolRow = document.createElement("div");
        toolRow.className = "capability-tool-row";
        const toolInfo = document.createElement("span");
        toolInfo.className = "capability-tool-info";
        toolInfo.innerHTML = `<strong></strong><small></small>`;
        toolInfo.querySelector("strong").textContent = tool.label;
        toolInfo.querySelector("small").textContent = tool.detail ?? "";
        const debug = document.createElement("button");
        debug.type = "button";
        debug.className = "button secondary capability-debug";
        debug.textContent = t("inspector.debugTool");
        debug.title = t("inspector.debugToolNamed", { name: tool.label });
        debug.setAttribute("aria-label", debug.title);
        debug.addEventListener("click", (event) => { event.stopPropagation(); openToolDebugDialog(tool, mcp ? { serverID: id } : {}); });
        toolRow.append(toolInfo, debug);
        tools.append(toolRow);
      }
      text.append(tools);

      // The service header row toggles its tool list; the expanded state is
      // remembered per item so inspector re-renders don't collapse it.
      const toolsToggle = document.createElement("button");
      toolsToggle.type = "button";
      toolsToggle.className = "icon-button compact capability-tools-toggle";
      toolsToggle.title = t("inspector.toggleTools", { count: item.tools.length });
      toolsToggle.setAttribute("aria-label", toolsToggle.title);
      toolsToggle.setAttribute("aria-expanded", String(!tools.hidden));
      toolsToggle.innerHTML = `<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
      toolsToggle.addEventListener("click", (event) => {
        event.stopPropagation();
        if (expandedCapabilityTools.has(id)) expandedCapabilityTools.delete(id);
        else expandedCapabilityTools.add(id);
        tools.hidden = !expandedCapabilityTools.has(id);
        toolsToggle.setAttribute("aria-expanded", String(!tools.hidden));
      });
      row.append(toolsToggle);
    }
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "icon-button compact capability-remove";
    remove.textContent = "×";
    remove.title = t(removeKey);
    remove.setAttribute("aria-label", t(removeKey));
    remove.addEventListener("click", () => onRemove(id));
    row.append(text, remove);
    list.append(row);
  }
  const fade = document.createElement("div");
  fade.className = "capability-scroll-fade";
  fade.hidden = true;
  const syncFade = () => {
    fade.hidden = !(list.scrollHeight > list.clientHeight
      && list.scrollTop + list.clientHeight < list.scrollHeight - 1);
  };
  list.addEventListener("scroll", syncFade);
  // Defer the first measurement until the list is in the DOM and laid out.
  requestAnimationFrame(syncFade);
  container.append(list, fade);
  return container;
}

function openToolDebugDialog(tool, options = {}) {
  const backdrop = document.createElement("div");
  backdrop.className = "dialog-backdrop capability-picker-backdrop";

  const panel = document.createElement("section");
  panel.className = "capability-picker tool-debug-dialog";
  panel.setAttribute("role", "dialog");
  panel.setAttribute("aria-modal", "true");

  const header = document.createElement("div");
  header.className = "capability-picker-header";
  const headerText = document.createElement("div");
  headerText.className = "tool-debug-heading";
  headerText.innerHTML = `<h2></h2><span class="tool-debug-id"></span>`;
  headerText.querySelector("h2").textContent = tool.label;
  headerText.querySelector(".tool-debug-id").textContent = tool.id;
  const close = document.createElement("button");
  close.type = "button";
  close.className = "icon-button dialog-close";
  close.setAttribute("aria-label", t("common.close"));
  close.innerHTML = `<svg viewBox="0 0 24 24"><path d="m7 7 10 10M17 7 7 17" /></svg>`;
  header.append(headerText, close);

  const body = document.createElement("div");
  body.className = "capability-picker-body tool-debug-body";
  if (tool.detail) {
    const description = document.createElement("p");
    description.className = "tool-debug-description";
    description.textContent = tool.detail;
    body.append(description);
  }
  const parameters = Array.isArray(tool.parameters) ? tool.parameters : [];
  if (parameters.length) {
    body.append(renderToolParamDocs(parameters));
  }
  const argsField = document.createElement("div");
  argsField.className = "field";
  argsField.innerHTML = `<label>${t("inspector.debugInputArgs")}</label>`;
  const argsInput = document.createElement("textarea");
  argsInput.className = "debug-input tool-debug-json";
  argsInput.rows = 6;
  argsInput.spellcheck = false;
  argsInput.value = toolArgsTemplate(parameters);
  argsField.append(argsInput);
  body.append(argsField);

  const resultField = document.createElement("div");
  resultField.className = "field tool-debug-result-field";
  resultField.hidden = true;
  const resultLabel = document.createElement("label");
  resultLabel.textContent = t("inspector.debugResult");
  const resultOutput = document.createElement("pre");
  resultOutput.className = "tool-debug-result";
  resultField.append(resultLabel, resultOutput);
  body.append(resultField);

  const footer = document.createElement("div");
  footer.className = "capability-picker-footer";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "button secondary";
  cancel.textContent = t("common.cancel");
  const run = document.createElement("button");
  run.type = "button";
  run.className = "button primary";
  run.textContent = t("inspector.debugRunTool");
  footer.append(cancel, run);

  const teardown = () => {
    document.removeEventListener("keydown", onKey);
    backdrop.remove();
  };
  const onKey = (event) => { if (event.key === "Escape") teardown(); };

  run.addEventListener("click", async () => {
    resultField.hidden = false;
    resultOutput.classList.remove("error");
    let args;
    try {
      args = JSON.parse(argsInput.value || "{}");
    } catch (error) {
      resultOutput.classList.add("error");
      resultOutput.textContent = t("inspector.debugInvalidJson", { error: error?.message ?? String(error) });
      return;
    }
    run.disabled = true;
    run.textContent = t("inspector.debugRunning");
    resultOutput.textContent = t("inspector.debugRunning");
    try {
      const result = await api.debugTool(tool.id, args, {
        agentID: state.agentId,
        sessionID: state.sessionId,
        ontology: state.ontologyFile,
        mapping: state.mappingFile,
        serverID: options.serverID,
        binding: options.serverID ? state.ontologyBinding : null,
      });
      resultOutput.textContent = formatDebugResult(result);
    } catch (error) {
      resultOutput.classList.add("error");
      resultOutput.textContent = error?.message ?? String(error);
    } finally {
      run.disabled = false;
      run.textContent = t("inspector.debugRunTool");
    }
  });

  close.addEventListener("click", teardown);
  cancel.addEventListener("click", teardown);
  backdrop.addEventListener("click", (event) => { if (event.target === backdrop) teardown(); });
  document.addEventListener("keydown", onKey);
  panel.append(header, body, footer);
  backdrop.append(panel);
  document.body.append(backdrop);
  argsInput.focus();
}

// formatDebugResult pretty-prints the tool response; MCP tools return their
// payload as a JSON string inside `content`, which is parsed for readability.
function formatDebugResult(result) {
  if (result && typeof result.content === "string") {
    try {
      return JSON.stringify({ ...result, content: JSON.parse(result.content) }, null, 2);
    } catch {
      // Content is plain text — fall through to the generic rendering.
    }
  }
  return JSON.stringify(result, null, 2);
}

// renderToolParamDocs lists the tool's expected arguments so the user doesn't
// have to guess the JSON shape.
function renderToolParamDocs(parameters) {
  const list = document.createElement("dl");
  list.className = "tool-debug-params";
  for (const parameter of parameters) {
    const name = document.createElement("dt");
    name.className = "tool-debug-param-name";
    name.innerHTML = `<code></code><span class="tool-debug-param-type"></span><span class="tool-debug-param-required"></span>`;
    name.querySelector("code").textContent = parameter.name;
    name.querySelector(".tool-debug-param-type").textContent = parameter.type;
    const required = name.querySelector(".tool-debug-param-required");
    required.textContent = t(parameter.required ? "inspector.debugParamRequired" : "inspector.debugParamOptional");
    required.classList.toggle("optional", !parameter.required);
    const detail = document.createElement("dd");
    detail.textContent = parameter.detail ?? "";
    list.append(name, detail);
  }
  return list;
}

// toolArgsTemplate prefills the debug input with required arguments so the
// user fills values instead of recalling parameter names.
function toolArgsTemplate(parameters) {
  const required = parameters.filter((parameter) => parameter.required);
  if (!required.length) return "{}";
  const template = {};
  for (const parameter of required) template[parameter.name] = placeholderForType(parameter.type);
  return JSON.stringify(template, null, 2);
}

function placeholderForType(type) {
  if (type.startsWith("array")) return [];
  if (type === "integer" || type === "number") return 0;
  if (type === "boolean") return true;
  if (type === "object" || type === "map") return {};
  return "";
}

// openCapabilityPicker shows a modal where each option is a clickable card.
// Selection is expressed as an accented card (no checkbox glyph) and staged
// locally; nothing is committed until the user confirms. Mirrors the
// reference editor's add-skills / add-knowledge modal.
function openCapabilityPicker({ titleKey, options, selectedIDs, describe, emptyKey, countKey, onConfirm }) {
  const staged = new Set(selectedIDs);
  const backdrop = document.createElement("div");
  backdrop.className = "dialog-backdrop capability-picker-backdrop";

  const dialog = document.createElement("section");
  dialog.className = "capability-picker";
  dialog.setAttribute("role", "dialog");
  dialog.setAttribute("aria-modal", "true");

  const header = document.createElement("div");
  header.className = "capability-picker-header";
  const title = document.createElement("h2");
  title.textContent = t(titleKey);
  const close = document.createElement("button");
  close.type = "button";
  close.className = "icon-button dialog-close";
  close.setAttribute("aria-label", t("common.close"));
  close.innerHTML = `<svg viewBox="0 0 24 24"><path d="m7 7 10 10M17 7 7 17" /></svg>`;
  header.append(title, close);

  const body = document.createElement("div");
  body.className = "capability-picker-body";
  const cardList = document.createElement("div");
  cardList.className = "capability-picker-list";

  const footer = document.createElement("div");
  footer.className = "capability-picker-footer";
  const count = document.createElement("div");
  count.className = "capability-picker-count";
  const actions = document.createElement("div");
  actions.className = "capability-picker-actions";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "button secondary";
  cancel.textContent = t("common.cancel");
  const confirm = document.createElement("button");
  confirm.type = "button";
  confirm.className = "button primary";
  confirm.textContent = t("common.save");
  actions.append(cancel, confirm);
  footer.append(count, actions);

  const teardown = () => {
    document.removeEventListener("keydown", onKey);
    backdrop.remove();
  };
  const onKey = (event) => { if (event.key === "Escape") teardown(); };

  const syncCount = () => {
    count.textContent = countKey ? t(countKey, { count: staged.size }) : "";
    count.hidden = staged.size === 0;
  };

  const renderCards = () => {
    cardList.innerHTML = "";
    if (options.length === 0) {
      cardList.append(emptyState(t(emptyKey)));
      return;
    }
    for (const item of options) {
      const card = document.createElement("button");
      card.type = "button";
      card.className = "capability-picker-card";
      card.classList.toggle("selected", staged.has(item.id));
      card.setAttribute("aria-pressed", String(staged.has(item.id)));
      const text = document.createElement("span");
      text.className = "capability-text";
      text.innerHTML = `<strong></strong><small></small>`;
      text.querySelector("strong").textContent = item.label;
      text.querySelector("small").textContent = describe(item);
      const mark = document.createElement("span");
      mark.className = "capability-picker-check";
      mark.innerHTML = `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="m3 8 3.5 3.5L13 5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
      card.append(text, mark);
      card.addEventListener("click", () => {
        if (staged.has(item.id)) staged.delete(item.id);
        else staged.add(item.id);
        card.classList.toggle("selected", staged.has(item.id));
        card.setAttribute("aria-pressed", String(staged.has(item.id)));
        syncCount();
      });
      cardList.append(card);
    }
  };

  renderCards();
  syncCount();

  body.append(cardList);
  dialog.append(header, body, footer);
  backdrop.append(dialog);
  backdrop.addEventListener("click", (event) => { if (event.target === backdrop) teardown(); });
  close.addEventListener("click", teardown);
  cancel.addEventListener("click", teardown);
  confirm.addEventListener("click", () => {
    // Preserve original order for still-selected items, then append new picks.
    const next = [...selectedIDs.filter((id) => staged.has(id)),
      ...options.map((item) => item.id).filter((id) => staged.has(id) && !selectedIDs.includes(id))];
    teardown();
    onConfirm(next);
  });
  document.addEventListener("keydown", onKey);
  document.body.append(backdrop);
  confirm.focus();
}

function renderAgentTodoToggle(node) {
  const enabled = Boolean(node.config.enable_todo_list);
  const { section } = renderConfigGroup("inspector.todoList", enabled ? "inspector.todoListActiveTitle" : "inspector.todoListEmptyShort");
  // Header-only card like the HITL toggle: no body, no collapse chevron.
  section.querySelector(".config-group-body").remove();
  const toggle = document.createElement("button");
  toggle.type = "button";
  toggle.className = `toggle-switch${enabled ? " on" : ""}`;
  toggle.setAttribute("role", "switch");
  toggle.setAttribute("aria-checked", String(enabled));
  toggle.setAttribute("aria-label", enabled ? t("inspector.disableTodoList") : t("inspector.enableTodoList"));
  toggle.innerHTML = "<span></span>";
  toggle.addEventListener("click", () => {
    node.config.enable_todo_list = !enabled;
    markDirty();
    renderInspector();
  });
  section.querySelector(".config-group-header").append(toggle);
  return section;
}

function renderAgentMemoryToggle(node) {
  node.config.memory_config ??= { configured: false, enabled: false, window_size: 6 };
  const memory = node.config.memory_config;
  const enabled = Boolean(memory.enabled);
  const { section, body } = renderConfigGroup("inspector.memory", enabled ? "inspector.memoryActiveTitle" : "inspector.memoryEmptyShort");
  const toggle = document.createElement("button");
  toggle.type = "button";
  toggle.className = `toggle-switch${enabled ? " on" : ""}`;
  toggle.setAttribute("role", "switch");
  toggle.setAttribute("aria-checked", String(enabled));
  toggle.setAttribute("aria-label", enabled ? t("inspector.disableMemory") : t("inspector.enableMemory"));
  toggle.innerHTML = "<span></span>";
  toggle.addEventListener("click", () => {
    if (enabled) {
      memory.enabled = false;
    } else {
      // Opt in: keep any previously chosen window_size, defaulting to 6.
      memory.configured = true;
      memory.enabled = true;
      memory.window_size = Number.isInteger(memory.window_size) ? memory.window_size : 6;
    }
    markDirty();
    renderInspector();
  });
  section.querySelector(".config-group-header").append(toggle);

  if (!enabled) {
    // Header-only card like the HITL/todo toggles: no body, no collapse chevron.
    body.remove();
    return section;
  }

  const field = document.createElement("div");
  field.className = "field";
  field.innerHTML = `<label>${t("inspector.memoryWindowSize")}</label>`;
  const input = document.createElement("input");
  input.type = "number";
  input.min = "1";
  input.max = "50";
  input.value = memory.window_size;
  input.addEventListener("change", () => {
    const value = clamp(Number(input.value), 1, 50);
    input.value = String(value);
    memory.window_size = value;
    markDirty();
  });
  field.append(input);
  body.append(field);
  return section;
}

function renderHITLToggle(node) {
  const enabled = Boolean(node.config.hitl);
  const { section } = renderConfigGroup("inspector.hitl", enabled ? "inspector.hitlActiveTitle" : "inspector.hitlEmptyShort");
  // No body: the card is header-only, so applyCollapsibleConfigGroups leaves it
  // without a chevron and the header never toggles.
  section.querySelector(".config-group-body").remove();
  const toggle = document.createElement("button");
  toggle.type = "button";
  toggle.className = `toggle-switch${enabled ? " on" : ""}`;
  toggle.setAttribute("role", "switch");
  toggle.setAttribute("aria-checked", String(enabled));
  toggle.setAttribute("aria-label", enabled ? t("inspector.removeHITL") : t("inspector.enableHITL"));
  toggle.innerHTML = "<span></span>";
  toggle.addEventListener("click", () => {
    node.config.hitl = !enabled;
    markDirty();
    renderInspector();
  });
  section.querySelector(".config-group-header").append(toggle);
  return section;
}

function renderTimeline() {
  els.timeline.innerHTML = "";
  if (!state.timeline.length) {
    els.timeline.append(emptyState(t("run.timelineEmpty")));
    return;
  }
  for (const event of state.timeline) {
    const item = document.createElement("div");
    item.className = `timeline-item ${event.status}`;
    const node = state.nodes.find((candidate) => candidate.id === event.node_id);
    item.innerHTML = `
      <div class="timeline-main">
        <button class="timeline-title" type="button"></button>
        <div class="timeline-meta">${event.duration_ms ?? 0} ms</div>
      </div>
      <details>
        <summary>JSON</summary>
        <pre></pre>
      </details>
    `;
    const title = item.querySelector(".timeline-title");
    title.textContent = `${node?.name ?? event.node_id} · ${statusLabel(event.status)}`;
    title.title = t("run.viewLastRun");
    title.addEventListener("click", () => {
      if (!node) return;
      selectNode(node.id, true);
      render();
    });
    item.querySelector("pre").textContent = JSON.stringify(event, null, 2);
    els.timeline.append(item);
  }
}

async function loadAgentIntoEditor(agentId) {
  try {
    const data = await api.getAgentDraft(agentId);
    const dsl = data.definition;
    if (!dsl || !Array.isArray(dsl.nodes)) throw new Error("empty definition");

    const requiresSync = dsl.nodes.some((node) =>
      node.type === "agent" && modelSelectionNeedsReconciliation(node.agent_config ?? node.config ?? {}),
    );
    applyDSLToEditor(dsl);
    return { loaded: true, requiresSync };
  } catch (error) {
    // Fall back to the built-in demo skeleton so the canvas is never empty.
    const fallback = structuredClone(initialState);
    state.nodes = fallback.nodes;
    state.edges = fallback.edges;
    state.groups = fallback.groups;
    state.timeline = [];
    state.failureStrategy = fallback.failureStrategy;
    state.semanticBundleRef = null;
    state.ontologyRef = null;
    state.ontologyBinding = null;
    state.fundaryPipeline = null;
    state.ontologyFile = null;
    state.mappingFile = null;
    state.viewport = fallback.viewport;
    return { loaded: false, requiresSync: false };
  }
}

function applyDSLToEditor(dsl) {
  const edges = (dsl.edges ?? []).map((edge, index) => ({
    id: `edge-${index}`,
    source: edge.from,
    target: edge.to,
    sourceHandle: edge.source_handle ?? "",
  }));
  const positions = layeredLayout(dsl.nodes, edges);
  state.nodes = dsl.nodes.map((node) => ({
    id: node.id,
    type: node.type,
    name: node.id === node.type ? NODE_DEFS[node.type].defaultName : agentDisplayName(node.id),
    x: node.position?.x ?? positions[node.id]?.x ?? 100,
    y: node.position?.y ?? positions[node.id]?.y ?? 120,
    status: "idle",
    config: normalizeNodeConfig(node),
  }));
  state.edges = edges;
  state.failureStrategy = dsl.execution?.failure_strategy ?? "fail_fast";
  state.semanticBundleRef = dsl.semantic_bundle_ref ?? null;
  state.ontologyRef = dsl.ontology_ref ?? null;
  state.ontologyBinding = normalizeOntologyBinding(dsl.ontology_binding);
  state.fundaryPipeline = dsl.fundary_pipeline ?? null;
  state.ontologyFile = dsl.ontology_file ?? null;
  state.mappingFile = dsl.mapping_file ?? null;
  state.chatVariables = normalizeChatVariables(dsl.chat_variables);
  state.groups = normalizeGroups(dsl.groups);
  state.viewport = normalizeViewport(dsl.viewport);
  state.timeline = [];
  nodeRunMap = {};
  nodePanelMode = "settings";
  selectedEdgeId = null;
  selectedGroupId = null;
  hasSuccessfulWorkflowRun = false;
  pendingResume = null;
  resetNodeStatuses();
}

function saveDraft(reason = "manual") {
  if (reason === "manual" && !draftAutoSave.isDirty()) return persistDraft(reason);
  return draftAutoSave.flush(reason);
}

async function persistDraft(reason = "auto") {
  const payload = draftPayload(state);
  const agentId = payload.agent_id;
  const editorSnapshot = structuredClone(state);
  editorSnapshot.timeline = [];
  const hash = await contentHash(payload);
  if (hash === lastSyncedHash) {
    if (reason !== "manual" && !lastSavedAt) lastSavedAt = Date.now();
    setDraftState(reason === "manual" ? "draft.noChanges" : "draft.autoSaved", reason === "manual" ? "skipped" : "saved");
    return { synced: true, hash, error: null };
  }

  els.saveDraftButton.disabled = true;
  els.saveDraftButton.classList.add("is-saving");
  setDraftState("draft.saving", "saving");
  try {
    const record = {
      hash,
      saved_at: new Date().toISOString(),
      source: "local",
      reason,
    };

    let backendError = null;
    try {
      await api.saveAgentDraft(agentId, payload.dsl);
      record.source = "backend";
    } catch (error) {
      record.source = "local";
      record.backend_error = String(error.message ?? error);
      backendError = error instanceof Error ? error : new Error(record.backend_error);
    }

    const synced = record.source === "backend";
    const saveHistory = [...(editorSnapshot.saveHistory ?? []), record];
    editorSnapshot.saveHistory = saveHistory;
    if (state.agentId === agentId) {
      if (synced) {
        lastSyncedHash = hash;
        lastSavedAt = Date.now();
      }
      state.saveHistory.push(record);
      try {
        localStorage.setItem("ontoagent.demo.draft", JSON.stringify({
          hash,
          syncedHash: synced ? hash : lastSyncedHash,
          payload: editorSnapshot,
          saveHistory,
        }));
      } catch {
        // Backend persistence is authoritative; storage can be unavailable in
        // privacy-restricted browser contexts.
      }
      const automatic = reason !== "manual";
      setDraftState(
        synced ? (automatic ? "draft.autoSaved" : "draft.saved") : (automatic ? "draft.autoSaveFailed" : "draft.savedLocal"),
        synced ? "saved" : "error",
      );
      if (!automatic) {
        showToast(t(synced ? "draft.synced" : "draft.backendUnavailable"), synced ? "" : "error");
      }
      render();
    }
    return { synced, hash, error: backendError };
  } finally {
    els.saveDraftButton.disabled = false;
    els.saveDraftButton.classList.remove("is-saving");
  }
}

async function publishAgent() {
  if (!ensureWorkflowValid("publish")) return;
  if (!hasSuccessfulWorkflowRun) {
    showToast(t("validation.runBeforePublish"), "error");
    return;
  }
  els.publishButton.disabled = true;
  try {
    const draftSave = await saveDraft("publish");
    if (!draftSave.synced) {
      throw new Error(t("run.draftSyncRequired", { error: draftSave.error?.message ?? t("common.unknownError") }));
    }
    await api.publishAgent(state.agentId);
    setDraftState("publish.published", "saved");
    showToast(t("publish.success"));
  } catch (error) {
    setDraftState("publish.failed", "error");
    showToast(t("publish.failedDetail", { error: error.message ?? error }), "error");
  } finally {
    syncActionAvailability();
  }
}

async function runDebug() {
  if (!String(state.debugInput ?? "").trim()) return;
  if (!ensureWorkflowValid("run")) return;
  const runInputText = state.debugInput;
  const runInput = parseRunInput(runInputText);
  appendWorkflowChatMessage("user", runInputText);
  const replyMessageId = appendWorkflowChatMessage("assistant", "", "running");
  workflowChatPendingReplyId = replyMessageId;
  workflowChatStreamNodeId = findStreamingReplyNode(state.nodes, state.edges);
  updateWorkflowChatMessage(replyMessageId, { contentKey: "workflowRun.thinking", contentValues: {} });
  state.debugInput = "";
  els.debugInput.value = "";
  resetNodeStatuses();
  state.timeline = [];
  nodeRunMap = {};
  nodePanelMode = "settings";
  pendingResume = null;
  setActiveTab("debug");
  els.runSummary.textContent = t("run.connecting");
  setRunBusy("workflow", true);
  render();

  let backendCompleted = false;
  try {
    const draftSave = await saveDraft("run");
    if (!draftSave.synced) {
      throw new Error(t("run.draftSyncRequired", { error: draftSave.error?.message ?? t("common.unknownError") }));
    }
    await streamWorkflowRun({ input: runInput, mode: "draft" });
    backendCompleted = true;
    const failedEvent = state.timeline.find((event) => event.status === "failed");
    if (failedEvent) {
      const message = failedEvent.error || t("run.backendReportedFailure");
      els.runSummary.textContent = t("run.backendFailed", { error: message });
      showToast(t("run.backendFailed", { error: message }), "error");
      updateWorkflowChatMessage(replyMessageId, {
        content: message,
        contentKey: "",
        status: "failed",
        nodeCount: workflowChatNodeCount(),
      });
      workflowChatPendingReplyId = null;
      workflowChatStreamNodeId = null;
    } else if (pendingResume) {
      updateWorkflowChatMessage(replyMessageId, {
        content: "",
        contentKey: "run.waitingHuman",
        contentValues: { prompt: pendingResume.prompt },
        status: "waiting",
        nodeCount: workflowChatNodeCount(),
      });
    } else {
      els.runSummary.textContent = t("run.backendCompleted");
      updateWorkflowChatMessage(replyMessageId, {
        ...workflowChatOutput(),
        status: "completed",
        nodeCount: workflowChatNodeCount(),
      });
      workflowChatPendingReplyId = null;
      workflowChatStreamNodeId = null;
    }
  } catch (error) {
    const message = error.message ?? String(error);
    if (DEMO_MODE) {
      els.runSummary.textContent = t("run.backendUnavailable");
      await simulateSseRun();
      els.runSummary.textContent = t("run.localCompletedNoPublish");
      updateWorkflowChatMessage(replyMessageId, {
        ...workflowChatOutput(),
        status: "completed",
        nodeCount: workflowChatNodeCount(),
      });
      workflowChatPendingReplyId = null;
      workflowChatStreamNodeId = null;
    } else {
      applyClientRunFailure("workflow", runInput, message);
      els.runSummary.textContent = t("run.backendFailed", { error: message });
      showToast(t("run.backendFailed", { error: message }), "error");
      updateWorkflowChatMessage(replyMessageId, {
        content: message,
        contentKey: "",
        status: "failed",
        nodeCount: workflowChatNodeCount(),
      });
      workflowChatPendingReplyId = null;
      workflowChatStreamNodeId = null;
    }
  } finally {
    setRunBusy("workflow", false);
    const waiting = state.timeline.some((event) => event.status === "waiting_human") && pendingResume;
    hasSuccessfulWorkflowRun = successfulBackendRun(state.timeline, backendCompleted, Boolean(waiting));
    syncActionAvailability();
  }
}

async function runRequirementChange() {
  const requirement = String(state.debugInput ?? "").trim();
  if (!requirement || !state.agentId || requirementSession?.status === "running") return;

  const previousMessages = requirementSession?.agentId === state.agentId ? requirementSession.messages : [];
  const sessionId = requirementSession?.agentId === state.agentId && requirementSession.sessionId
    ? requirementSession.sessionId
    : `builder-${Date.now().toString(36)}`;
  requirementSession = createRequirementSession(state.agentId, sessionId);
  requirementSession.messages = previousMessages;
  workflowChatMessages = workflowChatMessages.filter((message) => message.channel !== "requirement");
  workflowChatMessages.push(...requirementSession.messages);
  appendWorkflowChatMessage("user", requirement, "completed", "requirement");
  const replyMessageId = appendWorkflowChatMessage("assistant", "", "running", "requirement");
  updateWorkflowChatMessage(replyMessageId, { contentKey: "workflowRun.requirementRunning" });
  requirementSession.messages = workflowChatMessages.filter((message) => message.channel === "requirement");
  state.debugInput = "";
  els.debugInput.value = "";
  requirementAbortController = new AbortController();
  syncRequirementRunningState();
  persistRequirementSession();
  scheduleRequirementWatchdog();

  const request = [
    `目标 Agent ID：${state.agentId}`,
    "",
    `用户需求：${requirement}`,
    "",
    "执行要求：先读取目标 Agent 当前状态。单节点局部配置修改优先使用 get_agent_node 和 update_agent_node；仅在节点增删、连线或多节点联动时读取完整 definition 并使用 save_agent_draft。",
    "该需求由用户在目标 Agent 编辑器内明确下发，视为已确认执行，无需再次请求人工确认。",
    "只保存草稿，不要发布；修改完成后简要说明变更结果。",
  ].join("\n");
  const builderInput = buildBuilderRunInput(request, {
    targetAgentID: state.agentId,
    ontologyBinding: state.ontologyBinding,
    ontologyRef: state.ontologyRef,
  });

  try {
    const draftSave = await saveDraft("requirement");
    if (!draftSave.synced) {
      throw new Error(t("run.draftSyncRequired", {
        error: draftSave.error?.message ?? t("common.unknownError"),
      }));
    }
    const response = await api.streamRun(
      "agent-builder",
      "",
      builderInput,
      requirementSession.sessionId,
      null,
      { signal: requirementAbortController.signal },
    );
    await consumeEventStream(response, (raw) => applyRequirementEvent(replyMessageId, normalizeRunEvent(raw)));
    if (requirementSession?.status !== "running") return;
    const reply = workflowChatMessages.find((message) => message.id === replyMessageId);
    if (reply?.status === "failed") throw new Error(reply.content || t("run.backendReportedFailure"));
    updateWorkflowChatMessage(replyMessageId, {
      content: reply?.content || t("workflowRun.requirementCompleted"),
      contentKey: "",
      status: "completed",
    });
    const loadResult = await loadAgentIntoEditor(state.agentId);
    if (!loadResult.loaded) throw new Error(t("workflowRun.requirementReloadFailed"));
    lastSyncedHash = await contentHash(draftPayload(state));
    lastSavedAt = Date.now();
    draftAutoSave.reset();
    setDraftState("draft.saved", "saved");
    requirementSession.status = "completed";
    requirementSession.messages = workflowChatMessages.filter((message) => message.channel === "requirement");
    clearRequirementWatchdog();
    render();
    showToast(t("workflowRun.requirementApplied"));
  } catch (error) {
    if (error?.name === "AbortError" || requirementSession?.status !== "running") return;
    updateWorkflowChatMessage(replyMessageId, {
      content: error.message ?? String(error),
      contentKey: "",
      status: "failed",
    });
    requirementSession.status = "failed";
    clearRequirementWatchdog();
    showToast(t("workflowRun.requirementFailed", { error: error.message ?? error }), "error");
  } finally {
    requirementAbortController = null;
    if (requirementSession) {
      requirementSession.messages = workflowChatMessages.filter((message) => message.channel === "requirement");
      persistRequirementSession();
    }
    syncRequirementRunningState();
  }
}

function applyRequirementEvent(replyMessageId, event) {
  const message = workflowChatMessages.find((candidate) => candidate.id === replyMessageId);
  if (!message || message.status !== "running") return;
  if (event.run_id && event.run_id !== "backend-run") {
    message.runId = event.run_id;
    requirementSession.runId = event.run_id;
  }
  if (event.node_id === "builder_agent") {
    if (event.type === "text_delta") {
      message.content = `${message.contentKey ? "" : message.content}${event.delta ?? ""}`;
      message.contentKey = "";
    } else if (event.type === "text_reset") {
      message.content = "";
      message.contentKey = "workflowRun.requirementRunning";
    } else if (event.type === "think_delta") {
      message.think = `${message.think ?? ""}${event.delta ?? ""}`;
    } else if (event.type === "todo_update") {
      message.todos = event.todos ?? [];
    } else if (event.status === "failed") {
      message.status = "failed";
      message.content = event.error || message.content;
      message.contentKey = "";
    }
  }
  if ((event.node_type === "end" || event.node_id === "end") && event.status === "success") {
    const finalText = workflowReplyText(event.output_json);
    if (finalText) message.content = finalText;
    message.contentKey = "";
    message.status = "completed";
  }
  requirementSession.messages = workflowChatMessages.filter((candidate) => candidate.channel === "requirement");
  persistRequirementSession();
  renderWorkflowDebugChat();
}

function stopRequirementChange(status = "stopped") {
  if (requirementSession?.status !== "running") return;
  requirementSession.status = status;
  requirementAbortController?.abort();
  requirementAbortController = null;
  clearRequirementWatchdog();
  const runningReply = [...workflowChatMessages].reverse().find(
    (message) => message.channel === "requirement" && message.role === "assistant" && message.status === "running",
  );
  if (runningReply) {
    runningReply.status = "failed";
    runningReply.content = t(status === "timed_out" ? "workflowRun.requirementTimedOut" : "workflowRun.requirementStopped");
    runningReply.contentKey = "";
  }
  requirementSession.messages = workflowChatMessages.filter((message) => message.channel === "requirement");
  persistRequirementSession();
  syncRequirementRunningState();
  renderWorkflowDebugChat();
}

function syncRequirementRunningState() {
  const running = workflowEditingLocked();
  document.body.classList.toggle("requirement-running", running);
  els.editorView.setAttribute("aria-busy", String(running));
  els.editorView.setAttribute("aria-readonly", String(running));
  els.editorLockStatus.hidden = !running;
  for (const surface of els.editorLockSurfaces) {
    surface.inert = running;
    surface.setAttribute("aria-disabled", String(running));
  }
  for (const button of document.querySelectorAll(".node-palette")) {
    button.draggable = !running;
  }
  if (running) cancelWorkflowEditingInteraction();
  els.saveDraftButton.disabled = running;
  els.runDebugButton.disabled = running || Boolean(activeRunMode) || ALITA_AGENT_ENTRY;
  els.publishButton.disabled = running || Boolean(activeRunMode) || ALITA_AGENT_ENTRY || !hasSuccessfulWorkflowRun || !validationResult.valid;
  els.cancelWorkflowRun.disabled = running;
  els.closeWorkflowRunDialog.disabled = running;
  syncWorkflowSendModeUI();
  syncActionAvailability();
}

function workflowEditingLocked() {
  return requirementSessionLocksEditor(requirementSession);
}

function cancelWorkflowEditingInteraction() {
  dragState = null;
  resetCanvasKeyboardState();
  els.canvas.classList.remove("is-connecting", "is-panning", "drag-over");
  clearConnectionDropTargets();
  const activeElement = document.activeElement;
  if (activeElement instanceof HTMLElement && els.editorLockSurfaces.some((surface) => surface.contains(activeElement))) {
    activeElement.blur();
  }
  renderEdges();
}

function scheduleRequirementWatchdog() {
  clearRequirementWatchdog();
  if (requirementSession?.status !== "running") return;
  const remaining = Math.max(0, requirementSession.deadlineAt - Date.now());
  requirementWatchdogTimer = window.setTimeout(() => stopRequirementChange("timed_out"), remaining);
}

function clearRequirementWatchdog() {
  if (requirementWatchdogTimer) window.clearTimeout(requirementWatchdogTimer);
  requirementWatchdogTimer = null;
}

function persistRequirementSession() {
  try {
    if (!requirementSession) localStorage.removeItem(REQUIREMENT_STORAGE_KEY);
    else localStorage.setItem(REQUIREMENT_STORAGE_KEY, JSON.stringify(requirementSession));
  } catch {
    // Requirement persistence is best-effort; the backend draft remains authoritative.
  }
}

function loadRequirementSession() {
  try {
    const session = normalizeRequirementSession(JSON.parse(localStorage.getItem(REQUIREMENT_STORAGE_KEY) || "null"));
    if (requirementSessionExpired(session)) {
      session.status = "timed_out";
      const reply = [...session.messages].reverse().find(
        (message) => message.role === "assistant" && message.status === "running",
      );
      if (reply) {
        reply.status = "failed";
        reply.contentKey = "workflowRun.requirementTimedOut";
      }
      localStorage.setItem(REQUIREMENT_STORAGE_KEY, JSON.stringify(session));
    }
    return session;
  } catch {
    return null;
  }
}

function persistPublishedChatSession() {
  restoredChatSession = normalizeChatSession({
    agentUID: publishedChatState.agentUID,
    chatID: publishedChatState.chatID,
    inputDraft: els.debugInput?.value ?? state.debugInput,
  });
  try {
    localStorage.setItem(CHAT_SESSION_STORAGE_KEY, JSON.stringify(restoredChatSession));
  } catch {
    // Chat messages and Run state remain authoritative in MySQL.
  }
}

function loadPublishedChatSession() {
  try {
    return normalizeChatSession(JSON.parse(
      localStorage.getItem(CHAT_SESSION_STORAGE_KEY) || "null",
    ));
  } catch {
    return createChatSession();
  }
}

async function restoreRequirementSession() {
  const session = requirementSession;
  if (!session) return;
  await openAgent(session.agentId);
  requirementSession = session;
  workflowSendMode = "requirement";
  state.debugInput = "";
  els.debugInput.value = "";
  workflowChatMessages = workflowChatMessages.filter((message) => message.channel !== "requirement");
  workflowChatMessages.push(...session.messages);
  workflowChatMessageSequence = Math.max(workflowChatMessageSequence, workflowChatMessages.length);
  openWorkflowRunDialog("debug");
  syncRequirementRunningState();
  if (session.status === "running") scheduleRequirementWatchdog();
  renderWorkflowDebugChat();
}

async function runSingleNode(nodeId, input, inputOverrides = null) {
  const node = state.nodes.find((candidate) => candidate.id === nodeId);
  if (!node || node.type === "end" || activeRunMode || !ensureNodeValid(node)) return;

  delete nodeRunMap[node.id];
  node.status = "idle";
  selectedNodeId = node.id;
  pendingResume = null;
  setActiveTab("config");
  setRunBusy("node", true, node.id);
  render();
  showToast(t("run.nodeRunning", { name: node.name }));

  const displayInput = inputOverrides ?? input;
  try {
    const draftSave = await saveDraft("run");
    if (!draftSave.synced) {
      throw new Error(t("run.draftSyncRequired", { error: draftSave.error?.message ?? t("common.unknownError") }));
    }
    await streamWorkflowRun({ nodeId: node.id, input, inputOverrides, mode: "draft" });
    const result = nodeRunMap[node.id];
    if (result?.status === "success") showToast(t("run.nodeCompletedToast", { name: node.name }));
    if (result?.status === "failed") showToast(t("run.nodeFailed", { error: result.error || t("run.backendReportedFailure") }), "error");
  } catch (error) {
    const message = error.message ?? String(error);
    if (DEMO_MODE) {
      showToast(t("run.nodeFallback"), "error");
      await simulateSingleNodeRun(node, displayInput);
    } else {
      applyClientRunFailure(node.id, displayInput, message, node.type);
      showToast(t("run.nodeFailed", { error: message }), "error");
    }
  } finally {
    setRunBusy("node", false);
    render();
  }
}

function setRunBusy(mode, isBusy, nodeId = null) {
  activeRunMode = isBusy ? mode : null;
  activeNodeRunId = isBusy && mode === "node" ? nodeId : null;
  els.runDebugButton.classList.toggle("is-running", isBusy && mode === "workflow");
  els.runDebugButton.setAttribute("aria-busy", String(isBusy && mode === "workflow"));
  els.runDebugButtonLabel.textContent = isBusy && mode === "workflow" ? t("editor.running") : t("editor.debugRun");
  const workflowRunning = isBusy && mode === "workflow";
  els.debugInput.disabled = workflowRunning || requirementSession?.status === "running";
  els.cancelWorkflowRun.disabled = workflowRunning;
  els.startWorkflowRun.classList.toggle("is-running", workflowRunning);
  syncWorkflowSendModeUI();
  syncActionAvailability();
}

async function streamWorkflowRun({ nodeId = "", input = state.debugInput, inputOverrides = null, mode = "draft" } = {}) {
  const response = mode === "published"
    ? await api.streamRun(state.agentId, nodeId, input, state.sessionId, inputOverrides)
    : await api.streamDraftRun(state.agentId, nodeId, input, state.sessionId, inputOverrides);
  await consumeEventStream(response, (event) => applyRunEvent(normalizeRunEvent(event)));
}

function applyClientRunFailure(nodeId, input, error, nodeType = "workflow") {
  applyRunEvent({
    run_id: `client-error-${Date.now().toString(36)}`,
    node_id: nodeId,
    node_type: nodeType,
    type: "node_failed",
    status: "failed",
    duration_ms: 0,
    input_json: input,
    output_json: null,
    error,
    timestamp: new Date().toISOString(),
    source: "client-error",
  });
}

async function simulateSseRun() {
  const orderedNodes = orderedRunnableNodes();
  const runId = `local-${Date.now().toString(36)}`;
  for (const node of orderedNodes) {
    const startedAt = performance.now();
    applyRunEvent({
      run_id: runId,
      node_id: node.id,
      type: "node_started",
      status: "running",
      duration_ms: 0,
      input_json: sampleInput(node),
      output_json: null,
      timestamp: new Date().toISOString(),
      source: "local-simulation",
    });
    await delay(360 + Math.random() * 420);
    applyRunEvent({
      run_id: runId,
      node_id: node.id,
      type: "node_completed",
      status: "success",
      duration_ms: Math.round(performance.now() - startedAt),
      input_json: sampleInput(node),
      output_json: sampleOutput(node),
      timestamp: new Date().toISOString(),
      source: "local-simulation",
    });
    await delay(120);
  }
}

async function simulateSingleNodeRun(node, input) {
  const runId = `local-node-${Date.now().toString(36)}`;
  const startedAt = performance.now();
  applyRunEvent({
    run_id: runId,
    node_id: node.id,
    node_type: node.type,
    type: "node_started",
    status: "running",
    duration_ms: 0,
    input_json: input,
    output_json: null,
    timestamp: new Date().toISOString(),
    source: "local-simulation",
  });
  await delay(420 + Math.random() * 360);
  applyRunEvent({
    run_id: runId,
    node_id: node.id,
    node_type: node.type,
    type: "node_completed",
    status: "success",
    duration_ms: Math.round(performance.now() - startedAt),
    input_json: input,
    output_json: sampleOutput(node),
    timestamp: new Date().toISOString(),
    source: "local-simulation",
  });
}

function applyRunEvent(event) {
  if (event.type === "text_delta") {
    appendWorkflowChatDelta(event);
    updateNodeStreamingRecord(event, applyNodeTextDelta);
    return;
  }
  if (event.type === "text_reset") {
    resetWorkflowChatDelta(event);
    updateNodeStreamingRecord(event, resetNodeTextStream);
    return;
  }
  if (event.type === "think_delta") {
    appendWorkflowChatThinkDelta(event);
    updateNodeStreamingRecord(event, applyNodeThinkDelta);
    return;
  }
  if (event.type === "todo_update") {
    // Todo snapshots are transient run state: they update the node run record
    // and the chat todo panel, but never enter the timeline or the text stream.
    rememberWorkflowChatRunId(event.run_id);
    if (event.node_id && event.node_id !== "workflow") {
      const record = applyNodeTodoSnapshot(nodeRunMap[event.node_id], event.todos);
      if (record) nodeRunMap[event.node_id] = record;
    }
    renderWorkflowDebugChat();
    render();
    return;
  }
  rememberWorkflowChatRunId(event.run_id);
  const node = state.nodes.find((candidate) => candidate.id === event.node_id);
  if (node) node.status = event.status;
  if (activeRunMode !== "node") state.timeline.push(event);
  updateNodeRunRecord(event);
  if (activeRunMode === "node" && event.node_id === activeNodeRunId) {
    nodePanelMode = "last-run";
    setActiveTab("config");
  }
  if (event.status === "waiting_human") {
    pendingResume = {
      runId: event.run_id,
      prompt: extractHumanPrompt(event),
      options: extractHumanOptions(event),
    };
    rememberWorkflowChatRunId(event.run_id);
  }
  render();
  if (event.status === "waiting_human") {
    renderResumePrompt();
  }
}

function updateNodeStreamingRecord(event, reducer) {
  if (!event.node_id || event.node_id === "workflow") return;
  const record = reducer(nodeRunMap[event.node_id], event);
  if (!record) return;
  const node = state.nodes.find((candidate) => candidate.id === event.node_id);
  if (node) node.status = "running";
  nodeRunMap[event.node_id] = record;
  if (activeRunMode === "node" && event.node_id === activeNodeRunId) {
    nodePanelMode = "last-run";
    setActiveTab("config");
  }
  render();
}

function extractHumanPrompt(event) {
  const output = event.output_json ?? event.raw?.output ?? event.output;
  if (output && typeof output === "object" && output.human_prompt) {
    return output.human_prompt;
  }
  return t("run.humanConfirmation");
}

function extractHumanOptions(event) {
  const output = event.output_json ?? event.raw?.output ?? event.output;
  if (output && typeof output === "object" && Array.isArray(output.options)) {
    return output.options;
  }
  return [];
}

function renderResumePrompt() {
  if (!pendingResume) return;
  els.runSummary.textContent = t("run.waitingHuman", { prompt: pendingResume.prompt });

  const item = document.createElement("div");
  item.className = "timeline-item waiting_human resume-box";
  item.innerHTML = `
    <div class="timeline-main">
      <div class="timeline-title">${t("run.needsHuman")}</div>
    </div>
    <p class="resume-prompt"></p>
  `;
  item.querySelector(".resume-prompt").textContent = pendingResume.prompt;

  const input = document.createElement("input");
  input.className = "debug-input";
  input.placeholder = t("run.humanInputPlaceholder");
  input.value = "approved";

  const options = document.createElement("div");
  options.className = "resume-options";
  for (const option of pendingResume.options ?? []) {
    const optionButton = document.createElement("button");
    optionButton.type = "button";
    optionButton.className = "button secondary resume-option";
    optionButton.textContent = option.label ?? option.id;
    optionButton.addEventListener("click", async () => {
      optionButton.disabled = true;
      await resumeRun(pendingResume.runId, input.value, option);
      optionButton.disabled = false;
    });
    options.append(optionButton);
  }

  const button = document.createElement("button");
  button.className = "button primary";
  button.type = "button";
  button.textContent = t("run.resume");
  button.addEventListener("click", async () => {
    button.disabled = true;
    await resumeRun(pendingResume.runId, input.value);
    button.disabled = false;
  });

  if (options.childElementCount > 0) item.append(options);
  item.append(input, button);
  els.timeline.append(item);
}

async function resumeRun(runId, humanInput, option) {
  if (workflowChatMode === "published" && publishedChatState.chatID) {
    await resumePublishedChatRun(runId, humanInput, option);
    return;
  }
  const replyMessageId = workflowChatPendingReplyId;
  const resumeTimelineStart = state.timeline.length;
  els.runSummary.textContent = t("run.resuming");
  pendingResume = null;
  if (replyMessageId) {
    updateWorkflowChatMessage(replyMessageId, {
      content: "",
      contentKey: "workflowRun.thinking",
      contentValues: {},
      status: "running",
    });
    setRunBusy("workflow", true);
  }
  let backendCompleted = false;
  try {
    const response = await api.resumeRun(runId, humanInput, option);
    await consumeEventStream(response, (event) => applyRunEvent(normalizeRunEvent(event)));
    backendCompleted = true;
    const resumeFailure = state.timeline.slice(resumeTimelineStart).find((event) => event.status === "failed");
    if (resumeFailure) {
      const message = resumeFailure.error || t("run.backendReportedFailure");
      els.runSummary.textContent = t("run.resumeFailed", { error: message });
      if (replyMessageId) {
        updateWorkflowChatMessage(replyMessageId, {
          content: message,
          contentKey: "",
          status: "failed",
          nodeCount: workflowChatNodeCount(),
        });
        workflowChatPendingReplyId = null;
        workflowChatStreamNodeId = null;
      }
    } else if (pendingResume) {
      if (replyMessageId) {
        updateWorkflowChatMessage(replyMessageId, {
          content: "",
          contentKey: "run.waitingHuman",
          contentValues: { prompt: pendingResume.prompt },
          status: "waiting",
          nodeCount: workflowChatNodeCount(),
        });
      }
    } else {
      els.runSummary.textContent = t("run.resumedCompleted");
      if (replyMessageId) {
        updateWorkflowChatMessage(replyMessageId, {
          ...workflowChatOutput(),
          status: "completed",
          nodeCount: workflowChatNodeCount(),
        });
        workflowChatPendingReplyId = null;
        workflowChatStreamNodeId = null;
      }
    }
  } catch (error) {
    const message = error.message ?? String(error);
    els.runSummary.textContent = t("run.resumeFailed", { error: message });
    if (replyMessageId) {
      updateWorkflowChatMessage(replyMessageId, {
        content: message,
        contentKey: "",
        status: "failed",
        nodeCount: workflowChatNodeCount(),
      });
      workflowChatPendingReplyId = null;
      workflowChatStreamNodeId = null;
    }
  } finally {
    if (replyMessageId) setRunBusy("workflow", false);
    hasSuccessfulWorkflowRun = successfulBackendRun(state.timeline, backendCompleted, Boolean(pendingResume));
    syncActionAvailability();
  }
}

async function resumePublishedChatRun(runId, humanInput, option) {
  const replyMessageId = pendingResume?.replyID || workflowChatPendingReplyId;
  const reply = workflowChatMessages.find((message) => message.id === replyMessageId);
  if (!reply || activeRunMode === "workflow") return;
  pendingResume = null;
  reply.status = "running";
  reply.contentKey = "workflowRun.thinking";
  reply.contentValues = {};
  updateWorkflowChatMessage(reply.id, reply);
  setRunBusy("workflow", true);
  try {
    publishedChatState.abortController = new AbortController();
    const response = await api.resumeChatRun(
      publishedChatState.chatID,
      runId,
      humanInput,
      option,
      { signal: publishedChatState.abortController.signal },
    );
    await consumePublishedChatStream(response, reply);
  } catch (error) {
    if (!reply.runId) {
      reply.status = "failed";
      reply.content = error.message ?? String(error);
      reply.contentKey = "";
      updateWorkflowChatMessage(reply.id, reply);
    } else {
      reply.status = "running";
      schedulePublishedChatRecovery();
    }
  } finally {
    publishedChatState.abortController = null;
    setRunBusy("workflow", false);
    try {
      await loadPublishedChatMessages();
      await loadPublishedChatList();
    } catch {
      schedulePublishedChatRecovery();
    }
  }
}

function updateNodeRunRecord(event) {
  if (!event.node_id || event.node_id === "workflow") return;
  const previous = nodeRunMap[event.node_id];
  const startsNewRecord = event.status === "running" || !previous || previous.runId !== event.run_id;
  const record = startsNewRecord
    ? {
        runId: event.run_id,
        nodeId: event.node_id,
        nodeType: event.node_type,
        status: event.status,
        startedAt: event.timestamp,
        finishedAt: null,
        durationMs: 0,
        input: event.input_json,
        output: null,
        error: "",
        process: null,
        source: event.source,
        events: [],
      }
    : { ...previous, events: [...previous.events] };

  record.status = event.status;
  record.nodeType = event.node_type ?? record.nodeType;
  record.durationMs = event.duration_ms ?? record.durationMs;
  record.source = event.source ?? record.source;
  if (event.input_json !== null && event.input_json !== undefined) record.input = event.input_json;
  if (event.output_json !== null && event.output_json !== undefined) record.output = event.output_json;
  if (event.process !== null && event.process !== undefined) record.process = event.process;
  if (event.error) record.error = event.error;
  if (event.status !== "running") record.finishedAt = event.timestamp;
  record.events.push(event);
  nodeRunMap[event.node_id] = record;
}

function rememberWorkflowChatRunId(runId) {
  if (!workflowChatPendingReplyId || !runId) return;
  const message = workflowChatMessages.find((candidate) => candidate.id === workflowChatPendingReplyId);
  if (message && !message.runId) message.runId = runId;
}

function loadStoredDraft() {
  try {
    const raw = localStorage.getItem("ontoagent.demo.draft");
    if (!raw) return null;
    const stored = JSON.parse(raw);
    if (stored?.payload) {
      initialState.saveHistory = stored.saveHistory ?? [];
      if (stored.payload.dsl) {
        const dsl = stored.payload.dsl;
        const edges = (dsl.edges ?? []).map((edge, index) => ({
          id: `edge-${index}`,
          source: edge.from,
          target: edge.to,
          sourceHandle: edge.source_handle ?? "",
        }));
        const positions = layeredLayout(dsl.nodes ?? [], edges);
        stored.payload = {
          agentId: stored.payload.agent_id ?? dsl.id ?? "default-data-query-agent",
          agentName: stored.payload.agent_name ?? agentDisplayName(dsl.id ?? "default-data-query-agent"),
          sessionId: stored.payload.session_id ?? "session-a",
          debugInput: "hello",
          failureStrategy: dsl.execution?.failure_strategy ?? "fail_fast",
          semanticBundleRef: dsl.semantic_bundle_ref ?? null,
          ontologyRef: dsl.ontology_ref ?? null,
          ontologyBinding: normalizeOntologyBinding(dsl.ontology_binding),
          fundaryPipeline: dsl.fundary_pipeline ?? null,
          ontologyFile: dsl.ontology_file ?? null,
          mappingFile: dsl.mapping_file ?? null,
          chatVariables: normalizeChatVariables(dsl.chat_variables),
          groups: normalizeGroups(dsl.groups),
          nodes: (dsl.nodes ?? []).map((node) => ({
            id: node.id,
            type: node.type,
            name: node.id === node.type ? NODE_DEFS[node.type].defaultName : agentDisplayName(node.id),
            x: node.position?.x ?? positions[node.id]?.x ?? 100,
            y: node.position?.y ?? positions[node.id]?.y ?? 120,
            status: "idle",
            config: normalizeNodeConfig(node),
          })),
          edges,
          saveHistory: stored.saveHistory ?? [],
          timeline: [],
        };
      }
      return stored;
    }
  } catch {
    return null;
  }
  return null;
}

function setActiveTab(name) {
  const isConfig = name === "config";
  els.configTab.classList.toggle("active", isConfig);
  els.debugTab.classList.toggle("active", !isConfig);
  els.configTab.setAttribute("aria-selected", String(isConfig));
  els.debugTab.setAttribute("aria-selected", String(!isConfig));
  els.configPanel.classList.toggle("active", isConfig);
  els.debugPanel.classList.toggle("active", !isConfig);
}

function getSelectedNode() {
  return state.nodes.find((node) => node.id === selectedNodeId) ?? null;
}

function getSelectedEdge() {
  return state.edges.find((edge) => edge.id === selectedEdgeId) ?? null;
}

function selectNode(nodeId, preferLastRun) {
  const changedNode = selectedNodeId !== nodeId;
  selectedNodeId = nodeId;
  selectedEdgeId = null;
  selectedGroupId = null;
  if (preferLastRun) {
    nodePanelMode = nodeRunMap[nodeId] ? "last-run" : "settings";
    setActiveTab("config");
    return;
  }
  if (changedNode && !nodeRunMap[nodeId]) nodePanelMode = "settings";
}

function selectEdge(edgeId) {
  selectedEdgeId = edgeId;
  selectedNodeId = null;
  selectedGroupId = null;
  nodePanelMode = "settings";
  setActiveTab("config");
}

function selectGroup(groupId) {
  selectedGroupId = groupId;
  selectedNodeId = null;
  selectedEdgeId = null;
  nodePanelMode = "settings";
}

function updateAgentConfig(node, key, value, parameterKey = "") {
  if (workflowEditingLocked()) return;
  if (parameterKey) {
    node.config.parameters ??= {};
    node.config.parameters[parameterKey] = value;
  } else {
    node.config[key] = value;
    if (key === "temperature") { node.config.parameters ??= {}; node.config.parameters.temperature = value; }
  }
  markDirty();
  renderNodes();
}

function applyProviderDefaults(node) {
  const models = modelIDs(node.config.provider);
  if (!models.includes(node.config.model_id)) node.config.model_id = defaultModelID(node.config.provider);
  for (const field of providerFields(node.config.provider, node.config.model_id)) {
    if (field.type === "select" && !field.options.includes(node.config[field.key])) {
      node.config[field.key] = field.options[0];
    }
    if (field.type === "number" && typeof node.config[field.key] !== "number") {
      if (field.parameterKey) { node.config.parameters ??= {}; if (typeof node.config.parameters[field.parameterKey] !== "number") node.config.parameters[field.parameterKey] = field.default ?? field.min ?? 0; }
      else {
        node.config[field.key] = field.default ?? field.min ?? 0;
        if (field.key === "temperature") { node.config.parameters ??= {}; node.config.parameters.temperature = node.config[field.key]; }
      }
    }
    if (field.type === "textarea" && typeof node.config[field.key] !== "string") {
      node.config[field.key] = "";
    }
  }
}

function resetNodeStatuses() {
  state.nodes.forEach((node) => {
    node.status = "idle";
  });
}

function orderedRunnableNodes() {
  const byId = new Map(state.nodes.map((node) => [node.id, node]));
  const ordered = [];
  const firstTrigger = state.nodes.find((node) => node.type === "trigger");
  if (!firstTrigger) return state.nodes;
  let current = firstTrigger;
  const seen = new Set();
  while (current && !seen.has(current.id)) {
    ordered.push(current);
    seen.add(current.id);
    const edge = state.edges.find((candidate) => candidate.source === current.id);
    current = edge ? byId.get(edge.target) : null;
  }
  return ordered.length ? ordered : state.nodes;
}

function sampleInput(node) {
  if (node.type === "trigger") return { input: state.debugInput || "debug" };
  if (node.type === "agent") return { provider: node.config.provider, model_id: node.config.model_id };
  if (node.type === "tool") return { skill_id: node.config.skill_id, tool_name: node.config.tool_name };
  if (node.type === "code") return { input: parseRunInput(state.debugInput) };
  if (node.type === "if_else") return { cases: node.config.cases.length };
  return { previous_status: "success" };
}

function inferNodeRunInput(node) {
  const incomingEdges = state.edges.filter((edge) => edge.target === node.id);
  for (const edge of incomingEdges) {
    const upstreamOutput = nodeRunMap[edge.source]?.output;
    if (upstreamOutput !== undefined && upstreamOutput !== null) return upstreamOutput;
  }
  return state.debugInput || "debug";
}

function formatEditableRunInput(value) {
  if (value === undefined || value === null) return "";
  if (typeof value === "string") return value;
  return JSON.stringify(value, null, 2);
}

function parseRunInput(value) {
  const text = String(value ?? "").trim();
  if (!text) return "";
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

function sampleOutput(node) {
  if (node.type === "trigger") return { accepted: true };
  if (node.type === "agent") return { message: "Simulated model response", temperature: node.config.temperature };
  if (node.type === "tool") return { content: "simulated", data: {} };
  if (node.type === "code") return Object.fromEntries(Object.keys(node.config.outputs ?? { result: {} }).map((key) => [key, "simulated"]));
  if (node.type === "if_else") return { result: true, selected_case_id: node.config.cases[0]?.id ?? node.config.else_case_id };
  return { completed: true };
}

function statusLabel(status) {
  if (status === "running") return t("status.running");
  if (status === "success") return t("status.success");
  if (status === "failed") return t("status.failed");
  if (status === "waiting_human") return t("status.waitingHuman");
  return t("status.idle");
}

function nodeDetail(node) {
  if (node.type === "agent") {
    return `${node.config.provider ?? "deepseek"} · ${node.config.model_id || t("model.unconfigured")}`;
  }
  if (node.type === "tool") return `${node.config.skill_id || "—"} · ${node.config.tool_name || "—"}`;
  if (node.type === "code") return `${node.config.language} · ${Object.keys(node.config.outputs ?? {}).length} ${t("code.outputCount")}`;
  if (node.type === "if_else") return t("ifElse.caseCount", { count: node.config.cases?.length ?? 0 });
  if (node.type === "variable_aggregator") return t("aggregator.variableCount", { count: node.config.variables?.length ?? 0 });
  if (node.type === "assigner") return t("assigner.assignmentCount", { count: node.config.assignments?.length ?? 0 });
  if (node.type === "parameter_extractor") return `${node.config.model_id || t("model.unconfigured")} · ${t("paramExtr.paramCount", { count: node.config.parameters?.length ?? 0 })}`;
  if (node.type === "end") return t("end.outputCount", { count: node.config.outputs?.length ?? 0 });
  return NODE_DEFS[node.type].detail;
}

function markDirty({ affectsExecution = true } = {}) {
  if (affectsExecution) hasSuccessfulWorkflowRun = false;
  validationResult = validateCurrentWorkflow();
  draftAutoSave.markDirty();
  syncNodeValidationState();
  renderValidationUI();
  syncActionAvailability();
}

async function flushDraftBeforeTransition() {
  if (els.editorView.classList.contains("active") && draftAutoSave.isDirty()) {
    await draftAutoSave.flush("navigation");
  }
}

function setDraftState(key, variant, values = {}) {
  draftPresentation = { key, variant, values };
  renderDraftState();
}

function renderDraftState() {
  const values = { ...draftPresentation.values };
  if (draftPresentation.key === "draft.autoSaved") {
    values.time = lastSavedAt
      ? new Date(lastSavedAt).toLocaleTimeString(currentLocale(), { hour: "2-digit", minute: "2-digit" })
      : "—";
  }
  els.draftState.textContent = t(draftPresentation.key, values);
  els.draftState.className = `draft-state ${draftPresentation.variant ?? ""}`.trim();
}

function refreshRunSummaryLocale() {
  if (pendingResume) {
    els.runSummary.textContent = t("run.waitingHuman", { prompt: pendingResume.prompt });
    return;
  }
  if (activeRunMode === "workflow") {
    els.runSummary.textContent = t("run.connecting");
    return;
  }
  if (!state.timeline.length) {
    els.runSummary.textContent = t("inspector.notRun");
    return;
  }
  const failed = state.timeline.find((event) => event.status === "failed");
  if (failed) {
    els.runSummary.textContent = t("run.backendFailed", { error: failed.error || t("run.backendReportedFailure") });
    return;
  }
  const local = state.timeline.some((event) => event.source === "local-simulation");
  els.runSummary.textContent = t(local ? "run.localCompletedNoPublish" : "run.backendCompleted");
}

function refreshOpenDialogLocale() {
  const maximizeKey = workflowChatMaximized ? "workflowRun.minimize" : "workflowRun.maximize";
  els.maximizeWorkflowRunDialog.setAttribute("aria-label", t(maximizeKey));
  els.maximizeWorkflowRunDialog.title = t(maximizeKey);
  els.workflowRunSendLabel.textContent = activeRunMode === "workflow" ? t("workflowRun.sending") : t("workflowRun.send");
  if (els.nodeRunDialog.hidden || !nodeRunDialogNodeId) return;
  const node = state.nodes.find((candidate) => candidate.id === nodeRunDialogNodeId);
  if (!node) return;
  els.nodeRunScopeName.textContent = node.name;
  els.nodeRunScopeType.textContent = NODE_DEFS[node.type].label;
  els.nodeRunDialogSubtitle.textContent = t("nodeRun.namedSubtitle", { name: node.name });
}

function emptyState(text) {
  const element = document.createElement("div");
  element.className = "empty-state";
  element.textContent = text;
  return element;
}

function hint(text, variant = "") {
  const element = document.createElement("div");
  element.className = `field-hint ${variant}`.trim();
  element.textContent = text;
  return element;
}

function onPointerMove(event) {
  if (workflowEditingLocked()) {
    if (dragState) cancelWorkflowEditingInteraction();
    return;
  }
  if (!dragState || event.pointerId !== dragState.pointerId) return;
  if (dragState.kind === "pan") {
    const deltaX = event.clientX - dragState.startClientX;
    const deltaY = event.clientY - dragState.startClientY;
    dragState.moved ||= Math.abs(deltaX) + Math.abs(deltaY) > 2;
    state.viewport = normalizeViewport({
      x: dragState.startViewportX + deltaX,
      y: dragState.startViewportY + deltaY,
      zoom: dragState.zoom,
    });
    renderViewport();
    return;
  }
  if (dragState.kind === "connect") {
    dragState.cursor = canvasPoint(event.clientX, event.clientY);
    updateConnectionDropTarget(event.clientX, event.clientY);
    renderEdges();
    return;
  }

  if (dragState.kind === "group" || dragState.kind === "group-resize") {
    const group = state.groups.find((candidate) => candidate.id === dragState.groupId);
    if (!group) return;
    const point = canvasPoint(event.clientX, event.clientY);
    if (dragState.kind === "group") {
      group.x = clamp(point.x - dragState.offsetX, -100000, 100000);
      group.y = clamp(point.y - dragState.offsetY, -100000, 100000);
      dragState.moved ||= Math.abs(group.x - dragState.startX) + Math.abs(group.y - dragState.startY) > 0.5;
    } else {
      const size = clampGroupSize(
        dragState.startWidth + (point.x - dragState.startPointX),
        dragState.startHeight + (point.y - dragState.startPointY),
      );
      dragState.moved ||= size.width !== group.width || size.height !== group.height;
      group.width = size.width;
      group.height = size.height;
    }
    const element = els.groupLayer.querySelector(`[data-group-id="${CSS.escape(group.id)}"]`);
    if (element) {
      element.style.transform = `translate(${group.x}px, ${group.y}px)`;
      element.style.width = `${group.width}px`;
      element.style.height = `${group.height}px`;
    }
    return;
  }

  const node = state.nodes.find((candidate) => candidate.id === dragState.nodeId);
  if (!node) return;
  const point = canvasPoint(event.clientX, event.clientY);
  node.x = clamp(point.x - dragState.offsetX, -100000, 100000);
  node.y = clamp(point.y - dragState.offsetY, -100000, 100000);
  dragState.moved ||= Math.abs(node.x - dragState.startX) + Math.abs(node.y - dragState.startY) > 0.5;
  const element = els.nodeLayer.querySelector(`[data-node-id="${CSS.escape(node.id)}"]`);
  if (element) element.style.transform = `translate(${node.x}px, ${node.y}px)`;
  renderEdges();
}

function canvasPoint(clientX, clientY) {
  return screenToFlow({ x: clientX, y: clientY }, els.canvas.getBoundingClientRect(), state.viewport);
}

function onCanvasPointerDown(event) {
  if (workflowEditingLocked()) return;
  if (![0, 1].includes(event.button) || event.target.closest("[data-canvas-control]")) return;
  if (event.target.closest(".workflow-node") && event.button === 0 && !spacePressed) return;
  if (event.button === 0 && !spacePressed) {
    const edgeID = hitTestEdge(
      state.nodes,
      state.edges,
      canvasPoint(event.clientX, event.clientY),
      { width: WORKFLOW_NODE_WIDTH, height: WORKFLOW_NODE_HEIGHT },
      11 / state.viewport.zoom,
    );
    if (edgeID) {
      event.preventDefault();
      selectEdge(edgeID);
      els.canvas.focus({ preventScroll: true });
      render();
      return;
    }
  }
  event.preventDefault();
  if (!event.target.closest(".workflow-node")) {
    selectedNodeId = null;
    selectedEdgeId = null;
    selectedGroupId = null;
    nodePanelMode = "settings";
    renderInspector();
    syncNodeSelection();
    renderEdges();
  }
  startCanvasPan(event);
}

function startConnection(event, node, kind, handleID) {
  if (workflowEditingLocked()) return;
  selectedEdgeId = null;
  const point = portPoint(node, kind, handleID, {
    width: WORKFLOW_NODE_WIDTH,
    height: WORKFLOW_NODE_HEIGHT,
  });
  dragState = {
    kind: "connect",
    pointerId: event.pointerId,
    originKind: kind,
    originNodeId: node.id,
    originHandle: handleID,
    cursor: point,
    dropTarget: null,
    moved: false,
  };
  els.canvas.classList.add("is-connecting");
  renderEdges();
}

function startCanvasPan(event) {
  if (workflowEditingLocked()) return;
  dragState = {
    kind: "pan",
    pointerId: event.pointerId,
    startClientX: event.clientX,
    startClientY: event.clientY,
    startViewportX: state.viewport.x,
    startViewportY: state.viewport.y,
    zoom: state.viewport.zoom,
    moved: false,
  };
  els.canvas.classList.add("is-panning");
}

function onPointerEnd(event) {
  if (workflowEditingLocked()) {
    if (dragState) cancelWorkflowEditingInteraction();
    return;
  }
  if (!dragState || event.pointerId !== dragState.pointerId) return;
  if (dragState.kind === "connect") {
    const connection = dragState;
    dragState = null;
    els.canvas.classList.remove("is-connecting");
    clearConnectionDropTargets();
    completeConnection(connection, event.clientX, event.clientY);
    return;
  }
  const didMove = dragState.moved;
  const kind = dragState.kind;
  dragState = null;
  els.canvas.classList.remove("is-panning");
  if (didMove) markDirty({ affectsExecution: false });
  if (didMove && kind === "pan") suppressNodeClickUntil = performance.now() + 250;
  if (kind === "node") renderNodes();
  // Rebuilding the group DOM on every pointerup would destroy the title
  // element between the two clicks of a double-click, so only re-render after
  // an actual move/resize.
  if (didMove && (kind === "group" || kind === "group-resize")) renderGroups();
}

function updateConnectionDropTarget(clientX, clientY) {
  clearConnectionDropTargets();
  const expectedKind = dragState.originKind === "source" ? "target" : "source";
  const port = document.elementFromPoint(clientX, clientY)?.closest(`.node-port[data-port-kind="${expectedKind}"]`);
  dragState.dropTarget = null;
  if (!port) return;

  const connection = connectionFromPorts(dragState, port);
  const validation = validateConnection(state.nodes, state.edges, connection);
  port.classList.add(validation.valid ? "drop-valid" : "drop-invalid");
  dragState.dropTarget = {
    nodeId: port.dataset.nodeId,
    handle: port.dataset.portHandle ?? "",
    kind: expectedKind,
    validation,
  };
}

function clearConnectionDropTargets() {
  for (const port of els.nodeLayer.querySelectorAll(".node-port.drop-valid, .node-port.drop-invalid")) {
    port.classList.remove("drop-valid", "drop-invalid");
  }
}

function completeConnection(connectionState, clientX, clientY) {
  if (workflowEditingLocked()) {
    renderEdges();
    return;
  }
  const expectedKind = connectionState.originKind === "source" ? "target" : "source";
  const port = document.elementFromPoint(clientX, clientY)?.closest(`.node-port[data-port-kind="${expectedKind}"]`);
  if (!port) {
    renderEdges();
    return;
  }
  const connection = connectionFromPorts(connectionState, port);
  const validation = validateConnection(state.nodes, state.edges, connection);
  if (!validation.valid) {
    showToast(t(`connection.error.${validation.reason}`), "error");
    renderEdges();
    return;
  }

  const edge = {
    id: `edge-${Date.now().toString(36)}-${state.edges.length + 1}`,
    source: connection.source,
    target: connection.target,
    ...(connection.sourceHandle ? { sourceHandle: connection.sourceHandle } : {}),
  };
  state.edges.push(edge);
  selectEdge(edge.id);
  markDirty();
  showToast(t("connection.created"));
  render();
}

function connectionFromPorts(connectionState, port) {
  if (connectionState.originKind === "source") {
    return {
      source: connectionState.originNodeId,
      target: port.dataset.nodeId,
      sourceHandle: connectionState.originHandle,
    };
  }
  return {
    source: port.dataset.nodeId,
    target: connectionState.originNodeId,
    sourceHandle: port.dataset.portHandle ?? "",
  };
}

function deleteEdge(edgeId) {
  if (workflowEditingLocked()) return;
  const index = state.edges.findIndex((edge) => edge.id === edgeId);
  if (index < 0) return;
  state.edges.splice(index, 1);
  if (selectedEdgeId === edgeId) selectedEdgeId = null;
  markDirty();
  showToast(t("connection.deleted"));
  render();
}

function deleteNode(nodeId) {
  if (activeRunMode || workflowEditingLocked()) return;
  const result = removeNodeFromWorkflow(state.nodes, state.edges, nodeId);
  if (!result.removed) return;
  state.nodes = result.nodes;
  state.edges = result.edges;
  delete nodeRunMap[nodeId];
  selectedNodeId = result.nextSelectedNodeId;
  selectedEdgeId = null;
  nodePanelMode = "settings";
  markDirty();
  showToast(t("canvas.nodeDeleted", { name: result.removed.name, count: result.removedEdgeCount }));
  render();
}

function onCanvasWheel(event) {
  if (workflowEditingLocked()) return;
  if (event.target.closest("[data-canvas-control]")) return;
  event.preventDefault();
  const rect = els.canvas.getBoundingClientRect();
  const delta = event.deltaMode === 1 ? event.deltaY * 16 : event.deltaY;
  const nextZoom = state.viewport.zoom * Math.exp(-delta * 0.0015);
  state.viewport = zoomAtPoint(state.viewport, nextZoom, {
    x: event.clientX - rect.left,
    y: event.clientY - rect.top,
  });
  renderViewport();
  markDirty({ affectsExecution: false });
}

function zoomCanvasByStep(direction) {
  setCanvasZoom(nextZoomStep(state.viewport.zoom, direction));
}

function setCanvasZoom(nextZoom) {
  if (!Number.isFinite(nextZoom)) return;
  state.viewport = zoomAtPoint(state.viewport, nextZoom, {
    x: els.canvas.clientWidth / 2,
    y: els.canvas.clientHeight / 2,
  });
  renderViewport();
  markDirty({ affectsExecution: false });
}

// autoLayoutNodes arranges nodes in a layered left-to-right graph layout
// using topological sorting and lane assignment for branching paths.
function autoLayoutNodes() {
  if (workflowEditingLocked()) return;
  const nodes = state.nodes;
  const edges = state.edges;
  if (!nodes || nodes.length === 0) return;

  const X_GAP = 300;
  const Y_GAP = 200;
  const X_START = 80;
  const Y_CENTER = 300;

  // Build adjacency and in-degree
  const adj = {};
  const inDeg = {};
  const parents = {};
  for (const n of nodes) {
    adj[n.id] = [];
    inDeg[n.id] = 0;
    parents[n.id] = [];
  }
  for (const e of edges) {
    if (adj[e.from]) adj[e.from].push({ to: e.to, handle: e.source_handle || "" });
    if (inDeg[e.to] !== undefined) inDeg[e.to]++;
    if (parents[e.to]) parents[e.to].push(e.from);
  }

  // Topological sort (BFS) to assign columns
  const queue = [];
  const col = {};
  for (const n of nodes) {
    if (inDeg[n.id] === 0) {
      queue.push(n.id);
      col[n.id] = 0;
    }
  }
  let maxCol = 0;
  while (queue.length > 0) {
    const cur = queue.shift();
    for (const { to } of adj[cur]) {
      col[to] = Math.max(col[to] || 0, col[cur] + 1);
      maxCol = Math.max(maxCol, col[to]);
      inDeg[to]--;
      if (inDeg[to] === 0) queue.push(to);
    }
  }

  // Group nodes by column
  const columns = [];
  for (let i = 0; i <= maxCol; i++) columns.push([]);
  for (const n of nodes) {
    const c = col[n.id] !== undefined ? col[n.id] : 0;
    columns[c].push(n.id);
  }

  // Assign y positions: center each column, spread nodes vertically
  const yPos = {};
  for (const column of columns) {
    const count = column.length;
    const totalHeight = (count - 1) * Y_GAP;
    const startY = Y_CENTER - totalHeight / 2;
    for (let i = 0; i < count; i++) {
      yPos[column[i]] = startY + i * Y_GAP;
    }
  }

  // Apply positions
  for (const n of nodes) {
    const c = col[n.id] !== undefined ? col[n.id] : 0;
    n.position = { x: X_START + c * X_GAP, y: yPos[n.id] };
  }

  renderNodes();
  renderEdges();
  fitCanvasView();
}

function fitCanvasView(persist = true) {
  state.viewport = fitViewport(
    state.nodes,
    { width: els.canvas.clientWidth, height: els.canvas.clientHeight },
    { width: WORKFLOW_NODE_WIDTH, height: WORKFLOW_NODE_HEIGHT },
  );
  renderViewport();
  if (persist) markDirty({ affectsExecution: false });
}

function onCanvasKeyDown(event) {
  if (!els.editorView.classList.contains("active") || isEditableTarget(event.target)) return;
  if (workflowEditingLocked()) return;
  if (event.key === "Escape" && dragState?.kind === "connect") {
    event.preventDefault();
    dragState = null;
    els.canvas.classList.remove("is-connecting");
    clearConnectionDropTargets();
    renderEdges();
    return;
  }
  if (["Delete", "Backspace"].includes(event.key) && selectedEdgeId) {
    event.preventDefault();
    deleteEdge(selectedEdgeId);
    return;
  }
  if (["Delete", "Backspace"].includes(event.key) && selectedNodeId) {
    event.preventDefault();
    deleteNode(selectedNodeId);
    return;
  }
  if (["Delete", "Backspace"].includes(event.key) && selectedGroupId) {
    event.preventDefault();
    deleteGroup(selectedGroupId);
    return;
  }
  if (event.code === "Space") {
    event.preventDefault();
    spacePressed = true;
    els.canvas.classList.add("space-pan-ready");
    return;
  }
  if (!(event.metaKey || event.ctrlKey)) return;
  if (["+", "="].includes(event.key)) {
    event.preventDefault();
    zoomCanvasByStep(1);
  } else if (event.key === "-") {
    event.preventDefault();
    zoomCanvasByStep(-1);
  } else if (event.key === "0") {
    event.preventDefault();
    fitCanvasView();
  }
}

function onCanvasKeyUp(event) {
  if (event.code === "Space") resetCanvasKeyboardState();
}

function resetCanvasKeyboardState() {
  spacePressed = false;
  els.canvas.classList.remove("space-pan-ready");
}

function isEditableTarget(target) {
  return target instanceof Element && Boolean(target.closest("input, textarea, select, [contenteditable='true']"));
}

function clamp(value, min, max) {
  return Math.min(Math.max(value, min), max);
}

function translateDefaultNodeNames(previousDefaults) {
  for (const node of state.nodes) {
    const previous = previousDefaults[node.type];
    const match = previous && node.name.match(new RegExp(`^${escapeRegExp(previous)}(?: (\\d+))?$`));
    if (match) node.name = `${NODE_DEFS[node.type].defaultName}${match[1] ? ` ${match[1]}` : ""}`;
  }
}

function escapeRegExp(value) {
  return String(value).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function escapeHTML(value) {
  return String(value).replace(/[&<>"']/g, (character) => ({
    "&": "&amp;",
    "<": "&lt;",
    ">": "&gt;",
    '"': "&quot;",
    "'": "&#39;",
  })[character]);
}

// highlightPromptTokens escapes free text and wraps every {{selector.path}}
// placeholder in a mark so the backdrop overlay can accent variables. Tokens
// are color-coded by kind: system inputs (sys.*), resolvable node outputs, and
// unknown selectors that won't resolve at run time. A trailing newline gets an
// extra break so the backdrop height tracks the textarea's scroll height.
function highlightPromptTokens(value, knownSelectors = null) {
  const text = String(value ?? "");
  let html = "";
  let lastIndex = 0;
  const pattern = /\{\{\s*([^{}]+?)\s*\}\}/g;
  let match;
  while ((match = pattern.exec(text)) !== null) {
    html += escapeHTML(text.slice(lastIndex, match.index));
    const kind = classifyPromptToken(match[1], knownSelectors);
    html += `<mark class="prompt-token ${kind}">${escapeHTML(match[0])}</mark>`;
    lastIndex = match.index + match[0].length;
  }
  html += escapeHTML(text.slice(lastIndex));
  if (text.endsWith("\n")) html += "\n";
  return html;
}

// classifyPromptToken maps a placeholder's inner selector to a highlight kind.
// A null knownSelectors set means the catalog is unavailable, so we don't flag
// anything as invalid — every well-formed token is treated as a plain variable.
function classifyPromptToken(inner, knownSelectors) {
  const normalized = formatSelector(inner.split("."));
  if (!normalized) return "is-invalid";
  if (normalized === "sys.input" || normalized.startsWith("sys.")) return "is-system";
  if (!knownSelectors) return "is-variable";
  return knownSelectors.has(normalized) ? "is-variable" : "is-invalid";
}

function delay(ms) {
  return new Promise((resolve) => window.setTimeout(resolve, ms));
}
