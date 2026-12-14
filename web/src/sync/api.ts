import { createEventStream, type EventStream } from "@/events/stream";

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

export interface SyncApiClient {
  getFile(signal?: AbortSignal): Promise<GetFileResult>;
  putFile(req: PutFileRequest, signal?: AbortSignal): Promise<PutFileResult>;
  subscribeEvents(handlers: SyncEventHandlers): SyncEventSubscription;
}

const FILE_PATH = "/api/file";

export function createSyncApiClient(
  fetchImpl: typeof fetch = fetch,
  events: EventStream = createEventStream(ignoreRender),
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
        const state = parseFileState(
          (await response.json()) as FileStatePayload,
        );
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
          const { revision } = (await response.json()) as { revision: number };
          return { kind: "ok", revision };
        }
        if (response.status === 409) {
          const state = parseFileState(
            (await response.json()) as FileStatePayload,
          );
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
      return events.subscribe({
        onOpen: handlers.onOpen,
        onError: handlers.onError,
        onEvent(type, data) {
          const state = parseMessageState(data);
          if (type === "scene" && state?.status === "ok") {
            handlers.onScene(state);
          } else if (type === "invalid" && state?.status === "invalid") {
            handlers.onInvalid(state);
          }
        },
      });
    },
  };
}

function ignoreRender(): void {}

function parseMessageState(data: unknown): FileStatePayload | null {
  if (typeof data !== "string") {
    return null;
  }
  try {
    return parseFileState(JSON.parse(data) as FileStatePayload);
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

function parseFileState(body: FileStatePayload): FileStatePayload | null {
  if (body?.status !== "ok" && body?.status !== "invalid") {
    return null;
  }
  const testDebounceMs = parseTestDebounceMs(body.testDebounceMs);
  const debounce = testDebounceMs === undefined ? {} : { testDebounceMs };
  if (body.status === "ok") {
    return {
      status: "ok",
      revision: body.revision,
      content: body.content,
      ...debounce,
    };
  }
  return {
    status: "invalid",
    revision: body.revision,
    error: body.error,
    ...debounce,
  };
}

function parseTestDebounceMs(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value > 0
    ? value
    : undefined;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
