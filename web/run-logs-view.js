import {
  buildTraceSteps,
  displayJSON,
  formatDuration,
  normalizeRunSummary,
  runQueryParams,
} from "./observability.js";
import { currentLocale, t } from "./i18n.js";

export function createRunLogsView({ api, onBack }) {
  return new RunLogsView(api, onBack);
}

class RunLogsView {
  constructor(api, onBack) {
    this.api = api;
    this.onBack = onBack;
    this.mode = "logs";
    this.page = 1;
    this.pageSize = 20;
    this.total = 0;
    this.runs = [];
    this.agents = [];
    this.selectedRunID = "";
    this.detail = null;
    this.detailTab = "trace";
    this.listRequest = 0;
    this.detailRequest = 0;
    this.elements = this.collectElements();
    this.bindEvents();
  }

  collectElements() {
    return {
      back: document.querySelector("#logsBackButton"),
      refresh: document.querySelector("#refreshRunLogsButton"),
      filters: document.querySelector("#runLogFilters"),
      reset: document.querySelector("#resetRunLogFilters"),
      agent: document.querySelector("#runLogAgentFilter"),
      status: document.querySelector("#runLogStatusFilter"),
      time: document.querySelector("#runLogTimeFilter"),
      runID: document.querySelector("#runLogIDFilter"),
      nodeID: document.querySelector("#runLogNodeFilter"),
      modeButtons: document.querySelectorAll("[data-log-mode]"),
      tableBody: document.querySelector("#runLogTableBody"),
      tableState: document.querySelector("#runLogTableState"),
      count: document.querySelector("#runLogCount"),
      previous: document.querySelector("#previousRunLogPage"),
      next: document.querySelector("#nextRunLogPage"),
      pageLabel: document.querySelector("#runLogPageLabel"),
      detailEmpty: document.querySelector("#runDetailEmpty"),
      detailView: document.querySelector("#runDetailView"),
      detailID: document.querySelector("#runDetailID"),
      detailMeta: document.querySelector("#runDetailMeta"),
      detailContent: document.querySelector("#runDetailContent"),
      closeDetail: document.querySelector("#closeRunDetail"),
      detailTabs: document.querySelectorAll("[data-run-detail-tab]"),
    };
  }

  bindEvents() {
    this.elements.back.addEventListener("click", () => this.onBack());
    this.elements.refresh.addEventListener("click", () => this.loadRuns());
    this.elements.filters.addEventListener("submit", (event) => {
      event.preventDefault();
      this.page = 1;
      void this.loadRuns();
    });
    this.elements.reset.addEventListener("click", () => {
      this.elements.agent.value = "";
      this.elements.status.value = "all";
      this.elements.time.value = "7d";
      this.elements.runID.value = "";
      this.elements.nodeID.value = "";
      this.page = 1;
      void this.loadRuns();
    });
    for (const button of this.elements.modeButtons) {
      button.addEventListener("click", () => this.activate(button.dataset.logMode));
    }
    this.elements.previous.addEventListener("click", () => {
      if (this.page <= 1) return;
      this.page -= 1;
      void this.loadRuns();
    });
    this.elements.next.addEventListener("click", () => {
      if (this.page >= this.pageCount()) return;
      this.page += 1;
      void this.loadRuns();
    });
    this.elements.closeDetail.addEventListener("click", () => this.clearDetail());
    for (const button of this.elements.detailTabs) {
      button.addEventListener("click", () => {
        this.detailTab = button.dataset.runDetailTab;
        this.renderDetail();
      });
    }
  }

  activate(mode = "logs") {
    this.mode = mode === "trace" ? "trace" : "logs";
    this.page = 1;
    this.detailTab = this.mode === "trace" ? "trace" : this.detailTab;
    this.renderMode();
    void this.loadRuns();
    if (this.mode === "trace") window.setTimeout(() => this.elements.runID.focus(), 0);
  }

  async openRun(runID) {
    const id = String(runID ?? "").trim();
    if (!id) return;
    this.mode = "trace";
    this.page = 1;
    this.detailTab = "trace";
    this.elements.agent.value = "";
    this.elements.status.value = "all";
    this.elements.time.value = "all";
    this.elements.runID.value = id;
    this.elements.nodeID.value = "";
    this.renderMode();
    await this.loadRuns();
    await this.selectRun(id);
  }

  setAgents(agents) {
    this.agents = [...(agents ?? [])];
    this.renderAgentOptions();
  }

  localeChanged() {
    this.renderAgentOptions();
    this.renderMode();
    this.renderRuns();
    this.renderDetail();
  }

  renderAgentOptions() {
    const current = this.elements.agent.value;
    this.elements.agent.innerHTML = "";
    this.elements.agent.append(new Option(t("logs.allApplications"), ""));
    for (const agent of this.agents) {
      const id = String(agent.agent_id ?? "");
      if (id) this.elements.agent.append(new Option(`${displayAgentName(id)} · ${id}`, id));
    }
    this.elements.agent.value = current;
  }

  renderMode() {
    for (const button of this.elements.modeButtons) {
      const active = button.dataset.logMode === this.mode;
      button.classList.toggle("active", active);
      button.setAttribute("aria-selected", String(active));
    }
  }

  filters() {
    return {
      agent_id: this.elements.agent.value,
      status: this.elements.status.value,
      time_range: this.elements.time.value,
      run_id: this.elements.runID.value,
      node_id: this.elements.nodeID.value,
      page: this.page,
      page_size: this.pageSize,
    };
  }

  async loadRuns() {
    const requestID = ++this.listRequest;
    this.setTableState(t("logs.loading"), "loading");
    this.elements.refresh.classList.add("is-loading");
    try {
      const payload = await this.api.listRuns(runQueryParams(this.filters()));
      if (requestID !== this.listRequest) return;
      this.runs = (payload.runs ?? []).map(normalizeRunSummary);
      this.total = Math.max(0, Number(payload.total) || 0);
      this.page = Math.max(1, Number(payload.page) || this.page);
      this.pageSize = Math.max(1, Number(payload.page_size) || this.pageSize);
      this.renderRuns();
      const exactRunID = this.elements.runID.value.trim();
      if (this.mode === "trace" && exactRunID) {
        const exact = this.runs.find((run) => run.run_id === exactRunID);
        if (exact) void this.selectRun(exact.run_id);
      }
    } catch (error) {
      if (requestID !== this.listRequest) return;
      this.runs = [];
      this.total = 0;
      this.renderRuns();
      this.setTableState(t("logs.loadFailed", { error: error.message ?? error }), "error");
    } finally {
      if (requestID === this.listRequest) this.elements.refresh.classList.remove("is-loading");
    }
  }

  renderRuns() {
    this.elements.tableBody.innerHTML = "";
    this.elements.count.textContent = t("logs.count", { count: this.total });
    const pageCount = this.pageCount();
    this.elements.pageLabel.textContent = t("logs.page", { page: this.page, pages: pageCount });
    this.elements.previous.disabled = this.page <= 1;
    this.elements.next.disabled = this.page >= pageCount;
    if (!this.runs.length) {
      this.setTableState(t("logs.empty"), "empty");
      return;
    }
    this.hideTableState();
    for (const run of this.runs) {
      const row = document.createElement("tr");
      row.classList.toggle("selected", run.run_id === this.selectedRunID);
      row.tabIndex = 0;
      row.innerHTML = `
        <td><button class="run-id-link" type="button"></button></td>
        <td><span class="run-agent-name"></span><small class="run-agent-id"></small></td>
        <td class="run-start-time"></td>
        <td><span class="run-status-chip ${statusTone(run.status)}"><i></i><span></span></span></td>
        <td class="run-duration"></td>
        <td class="run-node-count"></td>
        <td><svg class="run-row-arrow" viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 6 6-6 6"></path></svg></td>
      `;
      row.querySelector(".run-id-link").textContent = run.run_id;
      row.querySelector(".run-agent-name").textContent = run.agent_id ? displayAgentName(run.agent_id) : t("logs.unknownApplication");
      row.querySelector(".run-agent-id").textContent = run.agent_id || "—";
      row.querySelector(".run-start-time").textContent = formatDateTime(run.started_at);
      row.querySelector(".run-status-chip span").textContent = statusLabel(run.status);
      row.querySelector(".run-duration").textContent = formatDuration(run.duration_ms);
      row.querySelector(".run-node-count").textContent = t("logs.nodeCount", { count: run.node_count });
      row.addEventListener("click", () => this.selectRun(run.run_id));
      row.addEventListener("keydown", (event) => {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          void this.selectRun(run.run_id);
        }
      });
      this.elements.tableBody.append(row);
    }
  }

  setTableState(message, variant) {
    this.elements.tableState.textContent = message;
    this.elements.tableState.className = `logs-table-state ${variant}`;
    this.elements.tableState.hidden = false;
  }

  hideTableState() {
    this.elements.tableState.hidden = true;
  }

  pageCount() {
    return Math.max(1, Math.ceil(this.total / this.pageSize));
  }

  async selectRun(runID) {
    this.selectedRunID = runID;
    this.detail = null;
    this.renderRuns();
    this.showDetailLoading(runID);
    const requestID = ++this.detailRequest;
    try {
      const payload = await this.api.getRun(runID);
      if (requestID !== this.detailRequest) return;
      this.detail = {
        run: normalizeRunSummary(payload.run ?? {}),
        events: payload.events ?? [],
      };
      this.renderDetail();
    } catch (error) {
      if (requestID !== this.detailRequest) return;
      this.elements.detailContent.innerHTML = "";
      const state = document.createElement("div");
      state.className = "run-detail-state error";
      state.textContent = t("logs.detailLoadFailed", { error: error.message ?? error });
      this.elements.detailContent.append(state);
    }
  }

  showDetailLoading(runID) {
    this.elements.detailEmpty.hidden = true;
    this.elements.detailView.hidden = false;
    this.elements.detailID.textContent = runID;
    this.elements.detailMeta.textContent = t("logs.detailLoading");
    this.elements.detailContent.innerHTML = `<div class="run-detail-state loading">${escapeHTML(t("logs.detailLoading"))}</div>`;
  }

  clearDetail() {
    this.detailRequest += 1;
    this.selectedRunID = "";
    this.detail = null;
    this.elements.detailEmpty.hidden = false;
    this.elements.detailView.hidden = true;
    this.renderRuns();
  }

  renderDetail() {
    for (const button of this.elements.detailTabs) {
      const active = button.dataset.runDetailTab === this.detailTab;
      button.classList.toggle("active", active);
      button.setAttribute("aria-selected", String(active));
    }
    if (!this.detail) return;
    const run = this.detail.run;
    this.elements.detailEmpty.hidden = true;
    this.elements.detailView.hidden = false;
    this.elements.detailID.textContent = run.run_id;
    this.elements.detailMeta.innerHTML = "";
    const status = document.createElement("span");
    status.className = `run-status-chip ${statusTone(run.status)}`;
    status.innerHTML = `<i></i><span>${escapeHTML(statusLabel(run.status))}</span>`;
    this.elements.detailMeta.append(status, document.createTextNode(` · ${run.agent_id ? displayAgentName(run.agent_id) : t("logs.unknownApplication")}`));
    this.elements.detailContent.innerHTML = "";
    if (this.detailTab === "result") this.renderResult(run);
    else if (this.detailTab === "detail") this.renderMetadata(run);
    else this.renderTrace(this.detail.events);
  }

  renderResult(run) {
    const section = document.createElement("section");
    section.className = "run-detail-section";
    section.append(detailSectionTitle(t("logs.resultTitle")));
    const grid = document.createElement("div");
    grid.className = "run-io-grid";
    grid.append(valueCard(t("logs.input"), run.input), valueCard(t("logs.output"), run.output));
    section.append(grid);
    this.elements.detailContent.append(section);
  }

  renderMetadata(run) {
    const section = document.createElement("section");
    section.className = "run-detail-section";
    section.append(detailSectionTitle(t("logs.detailTitle")));
    const grid = document.createElement("dl");
    grid.className = "run-metadata-grid";
    const rows = [
      [t("logs.runID"), run.run_id],
      [t("logs.application"), run.agent_id || t("logs.unknownApplication")],
      [t("logs.status"), statusLabel(run.status)],
      [t("logs.startedAt"), formatDateTime(run.started_at)],
      [t("logs.finishedAt"), formatDateTime(run.finished_at)],
      [t("logs.updatedAt"), formatDateTime(run.updated_at)],
      [t("logs.duration"), formatDuration(run.duration_ms)],
      [t("logs.nodes"), String(run.node_count)],
      [t("logs.failedNode"), run.failed_node_id || "—"],
    ];
    for (const [label, value] of rows) {
      const term = document.createElement("dt");
      term.textContent = label;
      const description = document.createElement("dd");
      description.textContent = value;
      grid.append(term, description);
    }
    section.append(grid);
    this.elements.detailContent.append(section);
  }

  renderTrace(events) {
    const steps = buildTraceSteps(events);
    const section = document.createElement("section");
    section.className = "run-detail-section trace-section";
    section.append(detailSectionTitle(t("logs.traceTitle", { count: steps.length })));
    if (!steps.length) {
      const empty = document.createElement("div");
      empty.className = "run-detail-state empty";
      empty.textContent = t("logs.traceEmpty");
      section.append(empty);
      this.elements.detailContent.append(section);
      return;
    }
    const timeline = document.createElement("div");
    timeline.className = "trace-step-list";
    for (const [index, step] of steps.entries()) timeline.append(traceStep(step, index));
    section.append(timeline);
    this.elements.detailContent.append(section);
  }
}

function detailSectionTitle(text) {
  const title = document.createElement("h3");
  title.className = "run-detail-section-title";
  title.textContent = text;
  return title;
}

function valueCard(label, value) {
  const card = document.createElement("article");
  card.className = "run-value-card";
  const title = document.createElement("span");
  title.textContent = label;
  const pre = document.createElement("pre");
  pre.textContent = displayJSON(value);
  card.append(title, pre);
  return card;
}

function traceStep(step, index) {
  const item = document.createElement("details");
  item.className = `trace-step ${statusTone(step.status)}`;
  item.open = step.status === "failed" || index === 0;
  const summary = document.createElement("summary");
  summary.innerHTML = `
    <span class="trace-step-index">${index + 1}</span>
    <span class="trace-step-main"><strong></strong><small></small></span>
    <span class="run-status-chip ${statusTone(step.status)}"><i></i><span></span></span>
    <time>${escapeHTML(formatDuration(step.duration_ms))}</time>
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m8 10 4 4 4-4"></path></svg>
  `;
  summary.querySelector("strong").textContent = step.node_id || t("common.node");
  summary.querySelector("small").textContent = `${step.node_type || t("common.node")} · ${formatDateTime(step.started_at)}`;
  summary.querySelector(".run-status-chip span").textContent = statusLabel(step.status);
  const body = document.createElement("div");
  body.className = "trace-step-body";
  if (step.error) body.append(valueCard(t("logs.stepError"), step.error));
  body.append(valueCard(t("logs.stepInput"), step.input), valueCard(t("logs.stepOutput"), step.output));
  if (step.process !== undefined && step.process !== null) body.append(valueCard(t("logs.process"), step.process));
  else {
    const empty = document.createElement("p");
    empty.className = "trace-process-empty";
    empty.textContent = t("logs.noProcess");
    body.append(empty);
  }
  item.append(summary, body);
  return item;
}

function statusLabel(status) {
  return t({ completed: "logs.statusCompleted", failed: "logs.statusFailed", waiting_human: "logs.statusWaiting", running: "logs.statusRunning" }[status] ?? "logs.statusRunning");
}

function statusTone(status) {
  return { completed: "success", failed: "failed", waiting_human: "waiting", running: "running" }[status] ?? "running";
}

function formatDateTime(value) {
  if (!value) return "—";
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "—";
  return date.toLocaleString(currentLocale(), {
    year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit",
  });
}

function displayAgentName(agentID) {
  return String(agentID)
    .split(/[-_]/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(" ");
}

function escapeHTML(value) {
  return String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#039;");
}
