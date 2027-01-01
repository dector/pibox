import type { Context } from "@earendil-works/chord/context";
import type { createModels } from "@earendil-works/pi-ai/models";
import type {
  AgentState, Conversation, Harness, InputSubmissionDraft, ModelRef, Submission,
} from "@earendil-works/pi-durable";

type Options = Omit<InputSubmissionDraft, "type" | "content">;

export interface Agent {
  conversation: Conversation;
  ask(content: string, options?: Options): Promise<string>;
  submit(content: string, options?: Options): Promise<Submission>;
}

export interface AgentConfig {
  id?: string;
  instructions?: string;
  tools?: string[];
  model?: string;
  thinkingLevel?: AgentState["thinkingLevel"];
}

export interface Pi {
  context: Context;
  models: ReturnType<typeof createModels>;
  defaultModel: ModelRef | null;
  host: Record<string, (input: unknown) => Promise<unknown>>;
  harness(): Promise<Harness>;
  agent(config?: AgentConfig): Promise<Agent>;
}
