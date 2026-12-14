export interface SelectionViewport {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
  readonly zoom: number;
}

export interface SelectionPayload {
  readonly selectedElementIds: readonly string[];
  readonly viewport: SelectionViewport | null;
}

export interface SelectionApiClient {
  postSelection(payload: SelectionPayload, signal?: AbortSignal): Promise<void>;
}

const SELECTION_PATH = "/api/selection";

export function createSelectionApiClient(
  fetchImpl: typeof fetch = fetch,
): SelectionApiClient {
  return {
    async postSelection(payload, signal) {
      try {
        await fetchImpl(SELECTION_PATH, {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
          signal,
        });
      } catch {
        // Best-effort live selection channel: ignore aborts and network errors.
      }
    },
  };
}
