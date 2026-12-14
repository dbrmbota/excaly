import type { RenderNotificationHandler } from "@/events/stream";
import type { RenderDeps } from "./operation";
import { runRender } from "./operation";

export type LiveRenderDeps = RenderDeps;

export function createLiveRenderHandler(
  deps: LiveRenderDeps = {},
): RenderNotificationHandler {
  const inFlight = new Set<string>();

  return (requestId, signal) => {
    if (inFlight.has(requestId) || signal.aborted) {
      return;
    }
    inFlight.add(requestId);
    void runRender(requestId, signal, deps).finally(() =>
      inFlight.delete(requestId),
    );
  };
}
