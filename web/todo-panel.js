// Todo panel for agent node runs. todoViewModel is the pure, testable half:
// it normalizes the raw [{title, status}] snapshots carried by todo_update
// events and run records, tolerating unknown statuses. buildTodoPanel renders
// the view model into a .todo-panel card (status icon + title per row, done
// items struck through, progress count in the header).

const TODO_STATUSES = ["pending", "in_progress", "done"];

export function normalizeTodoStatus(status) {
  const text = String(status ?? "").toLowerCase();
  return TODO_STATUSES.includes(text) ? text : "pending";
}

export function todoViewModel(todos) {
  const items = (Array.isArray(todos) ? todos : [])
    .map((todo) => ({
      title: String(todo?.title ?? "").trim(),
      status: normalizeTodoStatus(todo?.status),
    }))
    .filter((todo) => todo.title !== "");
  return {
    items,
    total: items.length,
    done: items.filter((todo) => todo.status === "done").length,
    inProgress: items.filter((todo) => todo.status === "in_progress").length,
    pending: items.filter((todo) => todo.status === "pending").length,
  };
}

const TODO_STATUS_ICONS = { pending: "○", in_progress: "◐", done: "✓" };

// labels: { title, progress(viewModel), statusLabel(status) } — callers pass
// localized strings so this module stays i18n-free.
export function buildTodoPanel(todos, labels = {}) {
  const viewModel = todoViewModel(todos);
  const panel = document.createElement("section");
  panel.className = "todo-panel";

  const header = document.createElement("header");
  header.className = "todo-panel-header";
  const title = document.createElement("span");
  title.className = "todo-panel-title";
  title.textContent = labels.title ?? "Todos";
  const progress = document.createElement("span");
  progress.className = "todo-panel-progress";
  progress.textContent = typeof labels.progress === "function"
    ? labels.progress(viewModel)
    : `${viewModel.done}/${viewModel.total}`;
  header.append(title, progress);
  panel.append(header);

  const list = document.createElement("ul");
  list.className = "todo-panel-list";
  for (const item of viewModel.items) {
    const row = document.createElement("li");
    row.className = `todo-panel-item is-${item.status.replace("_", "-")}`;
    const icon = document.createElement("span");
    icon.className = "todo-panel-icon";
    icon.setAttribute("aria-hidden", "true");
    icon.textContent = TODO_STATUS_ICONS[item.status];
    const text = document.createElement("span");
    text.className = "todo-panel-item-title";
    text.textContent = item.title;
    if (typeof labels.statusLabel === "function") {
      row.title = labels.statusLabel(item.status);
    }
    row.append(icon, text);
    list.append(row);
  }
  panel.append(list);
  return panel;
}
