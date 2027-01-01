import type { Pi } from "../../js/pibox";
import type { ConversationView, LiveState } from "@earendil-works/pi-durable";

export default async function (pi: Pi) {
  const agent = await pi.agent({ id: "guide" });
  const watch = await agent.conversation.watch(pi.context);
  let last = "";
  function render(view: ConversationView) {
    const live = view.docs["pi.live"] as LiveState | undefined;
    const blocks = live?.generation?.message?.content ?? [];
    const text = blocks.map(b => b.type === "text" ? b.text : "").join("");
    if (text && text !== last) console.log("TS partial:", text);
    last = text;
  }
  try {
    render(watch.value);
    watch.start(async call => {
      if (call.kind === "value") render(call.value);
    });
    return await agent.ask("What is the capital of France?");
  } finally {
    await watch.stop();
  }
}
