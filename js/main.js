import * as chord from "@earendil-works/chord/context";
import * as durable from "@earendil-works/pi-durable";
import * as ai from "@earendil-works/pi-ai/models";
import { SqliteStorage } from "@earendil-works/pi-durable/storage/sqlite";
import { fauxProvider, fauxAssistantMessage } from "@earendil-works/pi-ai/providers/faux";
import { openAIResponsesApi } from "@earendil-works/pi-ai/api/openai-responses.lazy";
import { openAICompletionsApi } from "@earendil-works/pi-ai/api/openai-completions.lazy";
import { database } from "./sqlite.js";

// The importer exposes these same instances to user modules, not a second bundle.
globalThis.__durable = durable;
globalThis.__chord = chord;
globalThis.__models = ai;
const context = chord.BACKGROUND_CONTEXT;

const AgentConversation = durable.defineDocFamily({
  kind: "pibox.agent", scope: "session", family: true, version: 1,
  initial: () => ({ conversationId: null }),
  checkpointWhen: () => true,
});

function installProvider(models, config) {
  if (!config) return null;
  if (config.kind === "fake") {
    const fake = fauxProvider({ provider: "fake", models: [{ id: "fake" }] });
    fake.setResponses((config.responses ?? []).map(text => fauxAssistantMessage(text)));
    models.setProvider(fake.provider);
    return { provider: "fake", modelId: "fake" };
  }
  if (config.kind !== "openai") throw new Error(`Unknown provider: ${config.kind}`);
  const { baseURL: baseUrl, model, contextWindow, maxTokens } = config;
  const responses = config.api === "responses";
  const api = responses ? "openai-responses" : "openai-completions";
  const adapter = responses ? openAIResponsesApi() : openAICompletionsApi();
  if (responses) {
    // Stateless Responses gateways require an explicit instructions string.
    // Preserve the actual agent instructions in the SDK's input history.
    for (const method of ["stream", "streamSimple"]) {
      const stream = adapter[method];
      adapter[method] = (model, context, options) => stream(model, context, {
        ...options,
        onPayload: async (payload, model) => {
          const params = await options?.onPayload?.(payload, model) ?? payload;
          return { ...params, instructions: params.instructions ?? "", store: false };
        },
      });
    }
  }
  models.setProvider(ai.createProvider({
    id: "openai", name: "OpenAI", baseUrl,
    auth: { apiKey: { name: "openai", resolve: async () => ({ auth: { apiKey: "pibox-host" } }) } },
    models: [{
      id: model, name: model, provider: "openai", api, baseUrl,
      ...(responses ? { compat: { supportsMaxOutputTokens: false, promptCacheKeyMode: "disabled" } } : {}),
      reasoning: false, input: ["text"], contextWindow, maxTokens,
      cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
    }],
    api: { [api]: adapter },
  }));
  return { provider: "openai", modelId: model };
}

const host = new Proxy({}, {
  get(_, name) {
    if (typeof name !== "string" || name === "then") return undefined;
    return async input => {
      const result = JSON.parse(await globalThis.hostCall(name, JSON.stringify(input ?? null)));
      if (result.error != null) throw new Error(result.error);
      return result.value;
    };
  },
});

function textOf(messages) {
  return messages.flatMap(message => message.content)
    .filter(block => block.type === "text").map(block => block.text).join("");
}

function snapshot(view) {
  const live = view.docs["pi.live"] ?? {};
  const partial = live.generation?.message;
  const last = view.entries.findLast(entry => entry.kind === durable.AssistantEntry.kind);
  return {
    conversationId: view.conversation.id, busy: !!live.run,
    partial: partial ? textOf([partial]) : "",
    assistantId: last?.id, assistantText: textOf(last?.model ?? []),
    tools: live.tools, failure: live.runFailure,
  };
}

async function getConversation(harness, id, ctx) {
  const conversation = await harness.conversation(id, ctx);
  if (!conversation) throw new Error(`Unknown conversation: ${id}`);
  return conversation;
}

async function getAgent(harness, id) {
  const conversation = await getConversation(harness, id, context);
  const submit = (content, options = {}) =>
    conversation.submit({ ...options, type: "input", content }, context);
  async function ask(content, options = {}) {
    const submission = await submit(content, options);
    const settled = await submission.wait(context);
    if (settled.status !== "done" || settled.type !== "input") {
      throw new Error(`Submission ${submission.id}: ${JSON.stringify(settled)}`);
    }
    const entry = await conversation.commit(tx => tx.entry(durable.AssistantEntry, settled.answer), context);
    if (!entry) throw new Error(`Missing answer: ${settled.answer}`);
    return textOf(entry.model);
  }
  return { conversation, submit, ask };
}

async function open({ provider, sqlite, tools }) {
  const registry = durable.createRegistry();
  const installed = new Map((tools ?? []).map(spec => {
    const tool = durable.defineTool({
      ...spec,
      async execute(args) {
        const result = JSON.parse(await globalThis.hostTool(spec.name, JSON.stringify(args)));
        if (result.error != null) throw new Error(result.error);
        const text = typeof result.value === "string" ? result.value : JSON.stringify(result.value);
        return { output: [{ type: "text", text }] };
      },
    });
    return [spec.name, tool];
  }));
  if (installed.size) registry.install(durable.defineExtension({ name: "pibox", tools: [...installed.values()] }));
  const models = ai.createModels();
  const defaultModel = installProvider(models, provider);
  const storage = sqlite ? await SqliteStorage.open(database()) : new durable.MemoryStorage();
  const harness = await durable.Harness.open(storage, {
    models, registry,
    settings: { compaction: { enabled: false }, retry: { enabled: false } },
  }, context);

  async function agent({ id = "default", instructions, tools } = {}) {
    if (!defaultModel) throw new Error("Agent requires a model provider");
    const selected = (tools ?? []).map(name => {
      if (!installed.has(name)) throw new Error(`Unknown tool: ${name}`);
      return installed.get(name);
    });
    // Allocate and name the conversation atomically, even for concurrent callers.
    const conversationId = await harness.commit(async tx => {
      const mapping = await tx.doc(AgentConversation, id, null);
      if (mapping.conversationId !== null) return mapping.conversationId;
      const record = await tx.createConversation({ ownership: { kind: "ownerless" } });
      await durable.configure(tx, record.id, { model: defaultModel, thinkingLevel: "off", instructions, tools: selected });
      mapping.conversationId = record.id;
      return record.id;
    }, context);
    return getAgent(harness, conversationId);
  }
  return { context, models, defaultModel, host, agent, harness: async () => harness };
}

let pi;
async function dispatch(req, waiter, notify) {
  switch (req.method) {
    case "open":
      if (pi) throw new Error("Box already open");
      pi = await open(req);
      return null;
    case "run": {
      const script = await import(req.module);
      return script.default(pi, req.input);
    }
    case "agent":
      return (await pi.agent(req.config ?? {})).conversation.id;
    case "submit":
    case "ask": {
      const agent = await getAgent(await pi.harness(), req.id);
      const result = await agent[req.method](req.content, { requestId: req.requestId || undefined });
      return req.method === "submit" ? result.id : result;
    }
    case "entries": {
      const conversation = await getConversation(await pi.harness(), req.id, waiter);
      const { limit, cursor, ...query } = req.query;
      return conversation.entries(query, limit, cursor, waiter);
    }
    case "watch": {
      const conversation = await getConversation(await pi.harness(), req.id, waiter);
      const watch = await conversation.watch(waiter);
      const initial = snapshot(watch.value);
      watch.start(async call => {
        if (call.kind === "value") notify(JSON.stringify({ value: snapshot(call.value) }));
      });
      watch.closed.then(end => {
        const failed = end.kind === "failed" || end.kind === "listener_error";
        notify(JSON.stringify({ end: end.kind, error: failed ? String(end.error ?? end.kind) : undefined }));
      });
      return initial;
    }
    case "wait": {
      const submission = await (await pi.harness()).submission(req.id, waiter);
      if (!submission) throw new Error(`Unknown submission: ${req.id}`);
      return submission.wait(waiter);
    }
    case "close":
      if (pi) await (await pi.harness()).close(context);
      pi = undefined;
      return null;
    default:
      throw new Error(`Unknown method: ${req.method}`);
  }
}

export function call(req, complete, notify) {
  const observer = ["wait", "watch", "entries"].includes(req.method) ? chord.withCancel(context) : undefined;
  dispatch(req, observer?.context, notify)
    .then(value => JSON.stringify({ value: value ?? null }))
    .catch(error => JSON.stringify({ error: String(error?.message ?? error) || "Script failed" }))
    .then(complete);
  return observer?.cancel;
}
