import type { AppState } from "@excalidraw/excalidraw/types";
import type {
  SelectionApiClient,
  SelectionPayload,
  SelectionViewport,
} from "@/selection/api";

export const DEFAULT_SELECTION_DEBOUNCE_MS = 150;

export function extractSelectionPayload(
  appState: Partial<AppState> | null | undefined,
): SelectionPayload {
  const selected = appState?.selectedElementIds;
  const selectedElementIds: string[] = [];
  if (selected && typeof selected === "object") {
    for (const [id, isSelected] of Object.entries(selected)) {
      if (isSelected === true && id.length > 0) {
        selectedElementIds.push(id);
      }
    }
    selectedElementIds.sort();
  }

  return {
    selectedElementIds,
    viewport: extractViewport(appState),
  };
}

function extractViewport(
  appState: Partial<AppState> | null | undefined,
): SelectionViewport | null {
  if (!appState) {
    return null;
  }
  const { scrollX, scrollY, width, height, zoom } = appState;
  const zoomValue = zoom?.value;
  if (
    typeof scrollX !== "number" ||
    typeof scrollY !== "number" ||
    typeof width !== "number" ||
    typeof height !== "number" ||
    typeof zoomValue !== "number" ||
    !Number.isFinite(scrollX) ||
    !Number.isFinite(scrollY) ||
    !Number.isFinite(width) ||
    !Number.isFinite(height) ||
    !Number.isFinite(zoomValue) ||
    width < 0 ||
    height < 0 ||
    zoomValue <= 0
  ) {
    return null;
  }

  const roundedZoom = normalizeZero(Math.round(zoomValue * 1000) / 1000);
  if (roundedZoom <= 0) {
    return null;
  }

  return {
    x: normalizeZero(Math.round(-scrollX)),
    y: normalizeZero(Math.round(-scrollY)),
    width: normalizeZero(Math.round(width / zoomValue)),
    height: normalizeZero(Math.round(height / zoomValue)),
    zoom: roundedZoom,
  };
}

function normalizeZero(value: number): number {
  return value === 0 ? 0 : value;
}

export class SelectionReporter {
  private readonly api: SelectionApiClient;
  private readonly debounceMs: number;
  private active = true;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private inFlight: AbortController | null = null;
  private lastSentKey: string | null = null;
  private pendingKey: string | null = null;
  private pendingPayload: SelectionPayload | null = null;

  constructor(
    api: SelectionApiClient,
    debounceMs = DEFAULT_SELECTION_DEBOUNCE_MS,
  ) {
    this.api = api;
    this.debounceMs = debounceMs;
  }

  activate(): void {
    this.active = true;
  }

  deactivate(): void {
    this.active = false;
    this.clearTimer();
    this.abortInFlight();
    this.lastSentKey = null;
  }

  report(appState: Partial<AppState> | null | undefined): void {
    if (!this.active) {
      return;
    }
    const payload = extractSelectionPayload(appState);
    const key = JSON.stringify(payload);

    if (key === this.lastSentKey) {
      if (this.timer !== null) {
        this.clearTimer();
      }
      return;
    }
    if (this.timer !== null && key === this.pendingKey) {
      return;
    }

    this.clearTimer();
    this.pendingKey = key;
    this.pendingPayload = payload;
    this.timer = setTimeout(() => {
      this.timer = null;
      const next = this.pendingPayload;
      const nextKey = this.pendingKey;
      this.pendingPayload = null;
      this.pendingKey = null;
      if (
        !this.active ||
        next === null ||
        nextKey === null ||
        nextKey === this.lastSentKey
      ) {
        return;
      }
      this.abortInFlight();
      const controller = new AbortController();
      this.inFlight = controller;
      this.lastSentKey = nextKey;
      this.api.postSelection(next, controller.signal).finally(() => {
        if (this.inFlight === controller) {
          this.inFlight = null;
        }
      });
    }, this.debounceMs);
  }

  private clearTimer(): void {
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    this.pendingKey = null;
    this.pendingPayload = null;
  }

  private abortInFlight(): void {
    if (this.inFlight !== null) {
      this.inFlight.abort();
      this.inFlight = null;
    }
  }
}
