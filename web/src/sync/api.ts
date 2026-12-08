export type FileStatePayload =
  | {
      status: "ok";
      revision: number;
      content: Record<string, unknown>;
      testDebounceMs?: number;
    }
  | {
      status: "invalid";
      revision: number;
      error: string;
      testDebounceMs?: number;
    };

export type GetFileResult =
  | {
      kind: "ok";
      revision: number;
      content: Record<string, unknown>;
      testDebounceMs?: number;
    }
  | {
      kind: "invalid";
      revision: number;
      error: string;
      testDebounceMs?: number;
    }
  | { kind: "error"; status?: number; message: string };

export interface PutFileRequest {
  baseRevision: number;
  force: boolean;
  /** Pre-serialized JSON string from serializeAsJSON(..., "local") */
  serializedContent: string;
}

export type PutFileResult =
  | { kind: "ok"; revision: number }
  | { kind: "conflict"; state: FileStatePayload }
  | { kind: "error"; status?: number; message: string };

export type OkFileState = Extract<FileStatePayload, { status: "ok" }>;
export type InvalidFileState = Extract<FileStatePayload, { status: "invalid" }>;

export interface SyncEventHandlers {
  readonly onOpen: () => void;
  readonly onScene: (state: OkFileState) => void;
  readonly onInvalid: (state: InvalidFileState) => void;
  readonly onError: (event: { readonly closed: boolean }) => void;
}

export interface SyncEventSubscription {
  close(): void;
}

export interface EventSourceLike {
  readonly readyState: number;
  addEventListener(type: string, listener: (event: Event) => void): void;
  removeEventListener(type: string, listener: (event: Event) => void): void;
  close(): void;
}

export type EventSourceFactory = (url: string) => EventSourceLike;

export interface SyncApiClient {
  getFile(signal?: AbortSignal): Promise<GetFileResult>;
  putFile(req: PutFileRequest, signal?: AbortSignal): Promise<PutFileResult>;
  subscribeEvents(handlers: SyncEventHandlers): SyncEventSubscription;
}

const FILE_PATH = "/api/file";
const EVENTS_PATH = "/api/events";
// Matches the WHATWG EventSource.CLOSED constant even when the global is absent.
const EVENT_SOURCE_CLOSED = 2;

export function createSyncApiClient(
  fetchImpl: typeof fetch = fetch,
  eventSourceFactory: EventSourceFactory = defaultEventSourceFactory,
): SyncApiClient {
  return {
    async getFile(signal) {
      try {
        const response = await fetchImpl(FILE_PATH, {
          method: "GET",
          credentials: "same-origin",
          cache: "no-store",
          signal,
        });
        if (response.status !== 200) {
          return {
            kind: "error",
            status: response.status,
            message: "GET /api/file returned an error status",
          };
        }
        const state = parseFileState(await response.json());
        if (!state) {
          return {
            kind: "error",
            status: response.status,
            message: "GET /api/file returned an unexpected body",
          };
        }
        return toGetResult(state);
      } catch (error) {
        if (signal?.aborted) {
          throw error;
        }
        return { kind: "error", message: errorMessage(error) };
      }
    },
    async putFile(req, signal) {
      try {
        const response = await fetchImpl(FILE_PATH, {
          method: "PUT",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          // Raw splice: serializedContent must already be valid JSON.
          body: `{"baseRevision":${JSON.stringify(req.baseRevision)},"force":${JSON.stringify(req.force)},"content":${req.serializedContent}}`,
          signal,
        });
        if (response.status === 200) {
          const body: unknown = await response.json();
          const revision = isRecord(body) ? body.revision : undefined;
          if (typeof revision !== "number") {
            return {
              kind: "error",
              status: response.status,
              message: "PUT /api/file returned an unexpected body",
            };
          }
          return { kind: "ok", revision };
        }
        if (response.status === 409) {
          const state = parseFileState(await response.json());
          if (!state) {
            return {
              kind: "error",
              status: response.status,
              message: "PUT /api/file returned an unexpected conflict body",
            };
          }
          return { kind: "conflict", state };
        }
        return {
          kind: "error",
          status: response.status,
          message: "PUT /api/file returned an error status",
        };
      } catch (error) {
        if (signal?.aborted) {
          throw error;
        }
        return { kind: "error", message: errorMessage(error) };
      }
    },
    subscribeEvents(handlers) {
      const source = eventSourceFactory(EVENTS_PATH);
      let closed = false;
      const handleOpen = () => {
        if (!closed) {
          handlers.onOpen();
        }
      };
      const handleScene = (event: Event) => {
        const state = closed ? null : parseMessageState(event);
        if (state?.status === "ok") {
          handlers.onScene(state);
        }
      };
      const handleInvalid = (event: Event) => {
        const state = closed ? null : parseMessageState(event);
        if (state?.status === "invalid") {
          handlers.onInvalid(state);
        }
      };
      const handleError = () => {
        if (!closed) {
          handlers.onError({
            closed: source.readyState === EVENT_SOURCE_CLOSED,
          });
        }
      };

      source.addEventListener("open", handleOpen);
      source.addEventListener("scene", handleScene);
      source.addEventListener("invalid", handleInvalid);
      source.addEventListener("error", handleError);

      return {
        close() {
          if (closed) {
            return;
          }
          closed = true;
          source.removeEventListener("open", handleOpen);
          source.removeEventListener("scene", handleScene);
          source.removeEventListener("invalid", handleInvalid);
          source.removeEventListener("error", handleError);
          source.close();
        },
      };
    },
  };
}

function defaultEventSourceFactory(url: string): EventSourceLike {
  return new EventSource(url);
}

function parseMessageState(event: Event): FileStatePayload | null {
  const data = (event as MessageEvent).data;
  if (typeof data !== "string") {
    return null;
  }
  try {
    return parseFileState(JSON.parse(data));
  } catch {
    return null;
  }
}

function toGetResult(state: FileStatePayload): GetFileResult {
  const debounce =
    state.testDebounceMs === undefined
      ? {}
      : { testDebounceMs: state.testDebounceMs };
  return state.status === "ok"
    ? {
        kind: "ok",
        revision: state.revision,
        content: state.content,
        ...debounce,
      }
    : {
        kind: "invalid",
        revision: state.revision,
        error: state.error,
        ...debounce,
      };
}

function parseFileState(body: unknown): FileStatePayload | null {
  if (!isRecord(body)) {
    return null;
  }
  const { status, revision, content, error } = body;
  if (typeof revision !== "number") {
    return null;
  }
  const testDebounceMs = parseTestDebounceMs(body.testDebounceMs);
  const debounce = testDebounceMs === undefined ? {} : { testDebounceMs };
  if (status === "ok" && isRecord(content)) {
    return { status, revision, content, ...debounce };
  }
  if (status === "invalid" && typeof error === "string") {
    return { status, revision, error, ...debounce };
  }
  return null;
}

function parseTestDebounceMs(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value > 0
    ? value
    : undefined;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
