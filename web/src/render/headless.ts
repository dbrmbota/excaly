import "@/index.css";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import { type RenderDeps, runRender } from "./operation";

export function startHeadlessRender(
  deps?: RenderDeps,
  win: Pick<Window, "addEventListener" | "removeEventListener"> = window,
): () => void {
  configureExcalidrawAssetPath();
  const controller = new AbortController();
  const abort = () => controller.abort();
  win.addEventListener("pagehide", abort, { once: true });
  win.addEventListener("beforeunload", abort, { once: true });
  void runRender("headless", controller.signal, deps).finally(() => {
    win.removeEventListener("pagehide", abort);
    win.removeEventListener("beforeunload", abort);
  });
  return abort;
}

if (import.meta.env.MODE !== "test") {
  startHeadlessRender();
}
