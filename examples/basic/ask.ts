import type { Pi } from "../../js/pibox";
import { AssistantEntry } from "@earendil-works/pi-durable";

export default async function (pi: Pi, question: string) {
  const agent = await pi.agent({ id: "guide" });
  const submission = await agent.submit(question);
  const result = await submission.wait(pi.context);
  if (result.type !== "input" || result.status !== "done") {
    throw new Error(`Unexpected settlement: ${result.status}`);
  }
  const answer = await agent.conversation.commit(
    tx => tx.entry(AssistantEntry, result.answer), pi.context,
  );
  const block = answer?.model?.[0]?.content[0];
  if (typeof block === "string" || block?.type !== "text") throw new Error("Expected a text answer");
  return pi.host.format(block.text);
}
