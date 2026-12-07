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

export interface SyncApiClient {
  getFile(signal?: AbortSignal): Promise<GetFileResult>;
  putFile(req: PutFileRequest, signal?: AbortSignal): Promise<PutFileResult>;
}

const FILE_PATH = "/api/file";

export function createSyncApiClient(
  fetchImpl: typeof fetch = fetch,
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
  };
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
