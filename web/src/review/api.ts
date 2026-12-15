import { decodeNote, decodeNotesList, isValidNoteId } from "@/review/decode";
import type {
  Attempt,
  Note,
  NoteDraft,
  ReviewApi,
  Verdict,
} from "@/review/types";

export const MAX_REVIEW_BODY_BYTES = 64 * 1024;

export type ReviewApiErrorKind =
  | "invalid"
  | "oversize"
  | "not_found"
  | "unavailable"
  | "malformed"
  | "network"
  | "unexpected";

export class ReviewApiError extends Error {
  readonly kind: ReviewApiErrorKind;
  readonly status?: number;
  readonly definite: boolean;

  constructor(options: {
    readonly kind: ReviewApiErrorKind;
    readonly message: string;
    readonly status?: number;
    readonly definite: boolean;
  }) {
    super(options.message);
    this.name = "ReviewApiError";
    this.kind = options.kind;
    this.status = options.status;
    this.definite = options.definite;
  }
}

const NOTES_PATH = "/api/notes";
const SUBMIT_PATH = "/api/review/submit";

const VALID_VERDICTS = new Set<Verdict>([
  "approved",
  "approved_with_notes",
  "changes_requested",
]);

function isValidVerdict(value: unknown): value is Verdict {
  return typeof value === "string" && VALID_VERDICTS.has(value as Verdict);
}

function errorMessage(error: unknown): string {
  return error instanceof Error && error.message
    ? error.message
    : String(error);
}

async function readErrorMessage(
  response: Response,
  fallback: string,
): Promise<string> {
  try {
    const text = await response.text();
    if (!text) {
      return fallback;
    }
    const parsed = JSON.parse(text) as { error?: unknown } | null | undefined;
    if (typeof parsed?.error === "string" && parsed.error.trim().length > 0) {
      return parsed.error.trim();
    }
    return fallback;
  } catch {
    return fallback;
  }
}

async function readJsonBody(
  response: Response,
  context: string,
): Promise<unknown> {
  let text: string;
  try {
    text = await response.text();
  } catch (error) {
    throw new ReviewApiError({
      kind: "malformed",
      status: response.status,
      definite: false,
      message: `${context}: failed to read response body (${errorMessage(error)})`,
    });
  }
  try {
    return JSON.parse(text) as unknown;
  } catch {
    throw new ReviewApiError({
      kind: "malformed",
      status: response.status,
      definite: false,
      message: `${context}: server returned malformed JSON`,
    });
  }
}

async function mapHttpError(
  response: Response,
  context: string,
): Promise<ReviewApiError> {
  const status = response.status;
  if (status === 400 || status === 415 || status === 422) {
    return new ReviewApiError({
      kind: "invalid",
      status,
      definite: true,
      message: await readErrorMessage(
        response,
        `${context} rejected (${status})`,
      ),
    });
  }
  if (status === 413) {
    return new ReviewApiError({
      kind: "oversize",
      status,
      definite: true,
      message: await readErrorMessage(
        response,
        "Request body exceeds the 64 KiB limit",
      ),
    });
  }
  if (status === 404) {
    return new ReviewApiError({
      kind: "not_found",
      status,
      definite: true,
      message: await readErrorMessage(response, "Note not found"),
    });
  }
  if (status === 503) {
    return new ReviewApiError({
      kind: "unavailable",
      status,
      definite: true,
      message: await readErrorMessage(response, "Notes unavailable"),
    });
  }
  const definite = status >= 400 && status < 500;
  return new ReviewApiError({
    kind: "unexpected",
    status,
    definite,
    message: await readErrorMessage(
      response,
      `${context} failed with status ${status}`,
    ),
  });
}

function serializePostBody(value: unknown): string {
  const json = JSON.stringify(value);
  if (new TextEncoder().encode(json).byteLength > MAX_REVIEW_BODY_BYTES) {
    throw new ReviewApiError({
      kind: "oversize",
      status: 413,
      definite: true,
      message: "Request body exceeds the 64 KiB limit",
    });
  }
  return json;
}

export function createReviewApi(fetchImpl: typeof fetch = fetch): ReviewApi {
  async function request(
    path: string,
    init: RequestInit,
    signal: AbortSignal,
  ): Promise<Response> {
    if (signal.aborted) {
      throw new DOMException("The operation was aborted.", "AbortError");
    }
    try {
      return await fetchImpl(path, {
        ...init,
        credentials: "same-origin",
        cache: "no-store",
        signal,
      });
    } catch (error) {
      if (signal.aborted) {
        throw error;
      }
      throw new ReviewApiError({
        kind: "network",
        definite: false,
        message: errorMessage(error),
      });
    }
  }

  return {
    async refresh(signal): Promise<readonly Note[]> {
      const response = await request(NOTES_PATH, { method: "GET" }, signal);
      if (response.status !== 200) {
        throw await mapHttpError(response, "GET /api/notes");
      }
      const parsed = await readJsonBody(response, "GET /api/notes");
      const notes = decodeNotesList(parsed);
      if (notes === null) {
        throw new ReviewApiError({
          kind: "malformed",
          status: response.status,
          definite: false,
          message: "GET /api/notes returned an invalid notes list",
        });
      }
      return notes;
    },

    async add(input: NoteDraft, signal: AbortSignal): Promise<Note> {
      const body = serializePostBody({
        elementIds: input.elementIds,
        body: input.body,
      });
      const response = await request(
        NOTES_PATH,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body,
        },
        signal,
      );
      if (response.status !== 201) {
        if (response.ok) {
          throw new ReviewApiError({
            kind: "unexpected",
            status: response.status,
            definite: false,
            message: `POST /api/notes returned unexpected status ${response.status}`,
          });
        }
        throw await mapHttpError(response, "POST /api/notes");
      }
      const parsed = await readJsonBody(response, "POST /api/notes");
      const note = decodeNote(parsed);
      if (note === null) {
        throw new ReviewApiError({
          kind: "malformed",
          status: response.status,
          definite: false,
          message: "POST /api/notes returned an invalid note",
        });
      }
      return note;
    },

    async remove(id: string, signal: AbortSignal): Promise<void> {
      if (!isValidNoteId(id)) {
        throw new ReviewApiError({
          kind: "invalid",
          definite: true,
          message: "Invalid note ID",
        });
      }
      const response = await request(
        `${NOTES_PATH}/${encodeURIComponent(id)}`,
        { method: "DELETE" },
        signal,
      );
      if (response.status === 204) {
        const text = await response.text();
        if (text.length > 0) {
          throw new ReviewApiError({
            kind: "unexpected",
            status: 204,
            definite: false,
            message: "DELETE /api/notes returned an unexpected response body",
          });
        }
        return;
      }
      if (response.ok) {
        throw new ReviewApiError({
          kind: "unexpected",
          status: response.status,
          definite: false,
          message: `DELETE /api/notes returned unexpected status ${response.status}`,
        });
      }
      throw await mapHttpError(response, "DELETE /api/notes");
    },

    async submit(
      input: Pick<Attempt, "verdict" | "globalNote">,
      signal: AbortSignal,
    ): Promise<{ delivered: boolean }> {
      if (
        !isValidVerdict(input.verdict) ||
        typeof input.globalNote !== "string"
      ) {
        throw new ReviewApiError({
          kind: "invalid",
          definite: true,
          message: "Invalid review submission",
        });
      }
      const body = serializePostBody({
        verdict: input.verdict,
        globalNote: input.globalNote,
      });
      const response = await request(
        SUBMIT_PATH,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body,
        },
        signal,
      );
      if (response.status !== 200) {
        if (response.ok) {
          throw new ReviewApiError({
            kind: "unexpected",
            status: response.status,
            definite: false,
            message: `POST /api/review/submit returned unexpected status ${response.status}`,
          });
        }
        throw await mapHttpError(response, "POST /api/review/submit");
      }
      const parsed = await readJsonBody(response, "POST /api/review/submit");
      const delivered = (parsed as { delivered?: unknown } | null | undefined)
        ?.delivered;
      if (typeof delivered !== "boolean") {
        throw new ReviewApiError({
          kind: "malformed",
          status: response.status,
          definite: false,
          message: "POST /api/review/submit returned an invalid response",
        });
      }
      return { delivered };
    },
  };
}
