import http from "node:http";
import { randomUUID } from "node:crypto";

const port = Number(process.env.PORT || 19642);
const agent = {
  agent_uid: "00000000-0000-4000-8000-00000000a001",
  agent_id: "acceptance-agent",
  state: "published",
  has_published: true,
  has_draft: true,
  node_count: 3,
  agent_node_count: 1,
  published_at: new Date().toISOString(),
};
const chats = [];
const messages = new Map();
const threads = [{
  thread_id: randomUUID(),
  target_agent_uid: agent.agent_uid,
  title: "Acceptance Builder",
  status: "active",
  created_at: new Date().toISOString(),
  updated_at: new Date().toISOString(),
}];
const turns = new Map([[
  threads[0].thread_id,
  [{
    turn_id: randomUUID(),
    run_id: "",
    role: "assistant",
    status: "completed",
    content: "Builder 历史已从服务端恢复。",
    metadata: {},
    created_at: new Date().toISOString(),
    updated_at: new Date().toISOString(),
  }],
]]);

const server = http.createServer(async (request, response) => {
  setCORS(response);
  if (request.method === "OPTIONS") {
    response.writeHead(204);
    response.end();
    return;
  }
  const url = new URL(request.url, `http://${request.headers.host}`);
  if (request.method === "GET" && url.pathname === "/agents") {
    json(response, 200, { agents: [agent] });
    return;
  }
  if (request.method === "GET" && /^\/agents\/[^/]+\/draft$/.test(url.pathname)) {
    json(response, 200, {
      agent_uid: agent.agent_uid,
      definition: {
        id: agent.agent_id,
        nodes: [
          { id: "trigger", type: "trigger", position: { x: 60, y: 80 } },
          {
            id: "agent",
            type: "agent",
            position: { x: 340, y: 80 },
            agent_config: { model_id: "acceptance-model" },
          },
          {
            id: "end",
            type: "end",
            position: { x: 620, y: 80 },
            end_config: { outputs: [{ name: "answer" }] },
          },
        ],
        edges: [{ from: "trigger", to: "agent" }, { from: "agent", to: "end" }],
      },
    });
    return;
  }
  if (request.method === "GET" && url.pathname === "/model-providers") {
    json(response, 200, { providers: [] });
    return;
  }
  if (request.method === "GET" && url.pathname === "/ui-catalog") {
    json(response, 200, {
      locales: ["zh-CN", "en-US"],
      application_types: [{
        id: "chatflow",
        name: { "zh-CN": "对话流", "en-US": "Chatflow" },
        description: { "zh-CN": "对话应用", "en-US": "Conversation app" },
      }],
      node_types: [],
      skills: [],
      mcp_servers: [],
    });
    return;
  }
  if (request.method === "GET" && url.pathname === "/chats") {
    const status = url.searchParams.get("status");
    json(response, 200, {
      chats: [...chats].reverse().filter((chat) => !status || chat.status === status),
      next_cursor: "",
    });
    return;
  }
  if (request.method === "GET" && url.pathname === "/builder/threads") {
    const status = url.searchParams.get("status");
    json(response, 200, {
      threads: [...threads].reverse().filter((thread) => !status || thread.status === status),
      next_cursor: "",
    });
    return;
  }
  if (request.method === "POST" && url.pathname === "/builder/threads") {
    const payload = await readJSON(request);
    const thread = {
      thread_id: randomUUID(),
      target_agent_uid: payload.target_agent_id || "",
      title: payload.title || "Acceptance Builder",
      status: "active",
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    };
    threads.push(thread);
    turns.set(thread.thread_id, []);
    json(response, 201, { thread });
    return;
  }
  const threadMatch = url.pathname.match(/^\/builder\/threads\/([^/]+)$/);
  if (threadMatch) {
    const thread = threads.find((candidate) => candidate.thread_id === decodeURIComponent(threadMatch[1]));
    if (!thread || thread.status !== "active") {
      errorJSON(response, 404, "not_found", "resource not found");
      return;
    }
    if (request.method === "GET") {
      json(response, 200, { thread });
      return;
    }
    if (request.method === "DELETE") {
      thread.status = "archived";
      response.writeHead(204);
      response.end();
      return;
    }
  }
  const turnsMatch = url.pathname.match(/^\/builder\/threads\/([^/]+)\/turns$/);
  if (request.method === "GET" && turnsMatch) {
    const records = turns.get(decodeURIComponent(turnsMatch[1]));
    if (!records) {
      errorJSON(response, 404, "not_found", "resource not found");
      return;
    }
    json(response, 200, { turns: [...records].reverse(), next_before: "" });
    return;
  }
  const builderMessageMatch = url.pathname.match(/^\/builder\/threads\/([^/]+)\/messages$/);
  if (request.method === "POST" && builderMessageMatch) {
    const threadID = decodeURIComponent(builderMessageMatch[1]);
    const records = turns.get(threadID);
    if (!records) {
      errorJSON(response, 404, "not_found", "resource not found");
      return;
    }
    const payload = await readJSON(request);
    const runID = randomUUID();
    const now = new Date().toISOString();
    records.push({
      turn_id: randomUUID(), run_id: runID, role: "user", status: "completed",
      content: payload.content, metadata: {}, created_at: now, updated_at: now,
    });
    const assistant = {
      turn_id: randomUUID(), run_id: runID, role: "assistant", status: "completed",
      content: "Builder durable Thread 验收完成。", metadata: {},
      created_at: new Date(Date.now() + 1).toISOString(),
      updated_at: new Date(Date.now() + 1).toISOString(),
    };
    records.push(assistant);
    const thread = threads.find((candidate) => candidate.thread_id === threadID);
    thread.updated_at = new Date().toISOString();
    sse(response, [
      {
        type: "run_started", run_id: runID, message_id: assistant.turn_id,
        conversation_id: threadID,
      },
      {
        type: "run_completed", run_id: runID, message_id: assistant.turn_id,
        conversation_id: threadID, status: "completed", content: assistant.content,
      },
    ]);
    return;
  }
  if (request.method === "POST" && url.pathname === "/chats") {
    const payload = await readJSON(request);
    const chat = {
      chat_id: randomUUID(),
      agent_uid: agent.agent_uid,
      title: payload.title || "Acceptance chat",
      status: "active",
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    };
    chats.push(chat);
    messages.set(chat.chat_id, []);
    json(response, 201, { chat });
    return;
  }
  const chatMatch = url.pathname.match(/^\/chats\/([^/]+)$/);
  if (chatMatch) {
    const chat = chats.find((candidate) => candidate.chat_id === decodeURIComponent(chatMatch[1]));
    if (!chat || chat.status !== "active") {
      errorJSON(response, 404, "not_found", "resource not found");
      return;
    }
    if (request.method === "GET") {
      json(response, 200, { chat });
      return;
    }
    if (request.method === "DELETE") {
      chat.status = "archived";
      response.writeHead(204);
      response.end();
      return;
    }
  }
  const messagesMatch = url.pathname.match(/^\/chats\/([^/]+)\/messages$/);
  if (messagesMatch) {
    const chatID = decodeURIComponent(messagesMatch[1]);
    const records = messages.get(chatID);
    if (!records) {
      errorJSON(response, 404, "not_found", "resource not found");
      return;
    }
    if (request.method === "GET") {
      json(response, 200, { messages: [...records].reverse(), next_before: "" });
      return;
    }
    if (request.method === "POST") {
      const payload = await readJSON(request);
      const runID = randomUUID();
      const now = new Date().toISOString();
      records.push({
        message_id: randomUUID(),
        run_id: runID,
        role: "user",
        status: "completed",
        content: payload.content,
        created_at: now,
        updated_at: now,
      });
      const assistant = {
        message_id: randomUUID(),
        run_id: runID,
        role: "assistant",
        status: "streaming",
        content: "需要确认后继续。",
        metadata: {
          waiting_human: {
            human_prompt: "是否批准执行验收查询？",
            options: [{ id: "approve", label: "批准" }],
          },
        },
        created_at: new Date(Date.now() + 1).toISOString(),
        updated_at: new Date(Date.now() + 1).toISOString(),
      };
      records.push(assistant);
      const chat = chats.find((candidate) => candidate.chat_id === chatID);
      chat.updated_at = new Date().toISOString();
      sse(response, [
        {
          type: "run_started",
          run_id: runID,
          message_id: assistant.message_id,
          conversation_id: chatID,
        },
        {
          type: "workflow_event",
          run_id: runID,
          message_id: assistant.message_id,
          conversation_id: chatID,
          workflow_event: {
            run_id: runID,
            node_id: "approval",
            node_type: "agent",
            status: "waiting_human",
            timestamp: new Date().toISOString(),
            output: assistant.metadata.waiting_human,
          },
        },
        {
          type: "run_waiting_human",
          run_id: runID,
          message_id: assistant.message_id,
          conversation_id: chatID,
          status: "waiting_human",
          content: assistant.content,
        },
      ]);
      return;
    }
  }
  const resumeMatch = url.pathname.match(/^\/chats\/([^/]+)\/runs\/([^/]+)\/resume$/);
  if (request.method === "POST" && resumeMatch) {
    const chatID = decodeURIComponent(resumeMatch[1]);
    const runID = decodeURIComponent(resumeMatch[2]);
    const records = messages.get(chatID) || [];
    const assistant = records.find((record) => record.run_id === runID && record.role === "assistant");
    if (!assistant) {
      errorJSON(response, 404, "not_found", "resource not found");
      return;
    }
    assistant.status = "completed";
    assistant.content = "验收查询已批准并完成。";
    assistant.metadata = { think: "Resume used the Chat-specific durable route." };
    assistant.updated_at = new Date().toISOString();
    sse(response, [
      {
        type: "run_resumed",
        run_id: runID,
        message_id: assistant.message_id,
        conversation_id: chatID,
      },
      {
        type: "workflow_event",
        run_id: runID,
        message_id: assistant.message_id,
        conversation_id: chatID,
        workflow_event: {
          type: "text_delta",
          run_id: runID,
          node_id: "agent",
          node_type: "agent",
          status: "streaming",
          delta: "验收查询已批准并完成。",
          timestamp: new Date().toISOString(),
        },
      },
      {
        type: "run_completed",
        run_id: runID,
        message_id: assistant.message_id,
        conversation_id: chatID,
        status: "completed",
        content: assistant.content,
      },
    ]);
    return;
  }
  errorJSON(response, 404, "not_found", "resource not found");
});

server.listen(port, "127.0.0.1", () => {
  process.stdout.write(`mock Chat API listening on http://127.0.0.1:${port}\n`);
});

function setCORS(response) {
  response.setHeader("Access-Control-Allow-Origin", "*");
  response.setHeader("Access-Control-Allow-Headers", "Content-Type, X-API-Key, X-Request-ID, Accept");
  response.setHeader("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS");
}

function json(response, status, payload) {
  response.writeHead(status, { "Content-Type": "application/json" });
  response.end(JSON.stringify(payload));
}

function errorJSON(response, status, code, message) {
  json(response, status, {
    error: { code, message, request_id: "acceptance-request" },
  });
}

function sse(response, events) {
  response.writeHead(200, {
    "Content-Type": "text/event-stream",
    "Cache-Control": "no-cache",
    Connection: "keep-alive",
  });
  for (const event of events) {
    response.write(`event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
  }
  response.end();
}

async function readJSON(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  return JSON.parse(Buffer.concat(chunks).toString("utf8") || "{}");
}
