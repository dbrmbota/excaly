import { describe, expect, it, vi } from "vitest";
import {
  createReviewApi,
  MAX_REVIEW_BODY_BYTES,
  ReviewApiError,
} from "@/review/api";

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("createReviewApi", () => {
  it("fetches GET /api/notes with same-origin credentials, no-store, and signal", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(
        {
          notes: [
            {
              id: "n1",
              elementIds: ["r1"],
              body: "Check spacing",
              createdAt: "2026-01-01T00:00:00Z",
            },
          ],
        },
        200,
      ),
    );
    const api = createReviewApi(fetchMock as unknown as typeof fetch);
    const controller = new AbortController();

    const notes = await api.refresh(controller.signal);

    expect(notes).toEqual([
      {
        id: "n1",
        elementIds: ["r1"],
        body: "Check spacing",
        createdAt: "2026-01-01T00:00:00Z",
      },
    ]);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith("/api/notes", {
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      signal: controller.signal,
    });
  });

  it("posts POST /api/notes with JSON body and decodes 201 Note", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(
        {
          id: "n1",
          elementIds: ["r1", "r2"],
          body: "Needs label",
          createdAt: "2026-01-01T00:00:00Z",
        },
        201,
      ),
    );
    const api = createReviewApi(fetchMock as unknown as typeof fetch);
    const controller = new AbortController();

    const note = await api.add(
      { elementIds: ["r1", "r2"], body: "Needs label" },
      controller.signal,
    );

    expect(note.id).toBe("n1");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith("/api/notes", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        elementIds: ["r1", "r2"],
        body: "Needs label",
      }),
      signal: controller.signal,
    });
  });

  it("deletes DELETE /api/notes/{encodedId} on 204 and rejects invalid IDs locally", async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }));
    const api = createReviewApi(fetchMock as unknown as typeof fetch);
    const controller = new AbortController();

    await expect(
      api.remove("note:1+2#frag?x=1", controller.signal),
    ).resolves.toBeUndefined();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/notes/note%3A1%2B2%23frag%3Fx%3D1",
      {
        method: "DELETE",
        credentials: "same-origin",
        cache: "no-store",
        signal: controller.signal,
      },
    );

    fetchMock.mockClear();
    await expect(api.remove("../bad", controller.signal)).rejects.toMatchObject(
      {
        kind: "invalid",
        definite: true,
      },
    );
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("posts POST /api/review/submit and preserves literal delivered: false", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse({ delivered: false }, 200),
    );
    const api = createReviewApi(fetchMock as unknown as typeof fetch);
    const controller = new AbortController();

    const result = await api.submit(
      { verdict: "changes_requested", globalNote: "Fix auth flow" },
      controller.signal,
    );

    expect(result).toEqual({ delivered: false });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith("/api/review/submit", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        verdict: "changes_requested",
        globalNote: "Fix auth flow",
      }),
      signal: controller.signal,
    });
  });

  it("classifies 400, 404, 413, and 503 responses accurately with single attempt", async () => {
    const api400 = createReviewApi(
      vi.fn(async () =>
        jsonResponse({ error: "invalid note" }, 400),
      ) as unknown as typeof fetch,
    );
    await expect(
      api400.add(
        { elementIds: ["r1"], body: "bad" },
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({
      kind: "invalid",
      status: 400,
      definite: true,
      message: "invalid note",
    });

    const api404 = createReviewApi(
      vi.fn(async () =>
        jsonResponse({ error: "note not found" }, 404),
      ) as unknown as typeof fetch,
    );
    await expect(
      api404.remove("n1", new AbortController().signal),
    ).rejects.toMatchObject({
      kind: "not_found",
      status: 404,
      definite: true,
      message: "note not found",
    });

    const fetch413 = vi.fn(async () =>
      jsonResponse({ error: "request body too large" }, 413),
    );
    const api413 = createReviewApi(fetch413 as unknown as typeof fetch);
    await expect(
      api413.add(
        { elementIds: ["r1"], body: "x" },
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({
      kind: "oversize",
      status: 413,
      definite: true,
      message: "request body too large",
    });
    expect(fetch413).toHaveBeenCalledTimes(1);

    // Client-side 64 KiB guard rejects before hitting fetch.
    fetch413.mockClear();
    await expect(
      api413.submit(
        {
          verdict: "approved",
          globalNote: "a".repeat(MAX_REVIEW_BODY_BYTES),
        },
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({
      kind: "oversize",
      status: 413,
      definite: true,
    });
    expect(fetch413).not.toHaveBeenCalled();

    const fetch503 = vi.fn(async () =>
      jsonResponse({ error: "notes unavailable" }, 503),
    );
    const api503 = createReviewApi(fetch503 as unknown as typeof fetch);
    await expect(
      api503.refresh(new AbortController().signal),
    ).rejects.toMatchObject({
      kind: "unavailable",
      status: 503,
      definite: true,
      message: "notes unavailable",
    });
    expect(fetch503).toHaveBeenCalledTimes(1);
  });

  it("treats malformed success payloads and 500s as uncertain without retrying", async () => {
    const fetchMalformedNotes = vi.fn(async () =>
      jsonResponse({ notes: [{ id: "bad" }] }, 200),
    );
    const api1 = createReviewApi(
      fetchMalformedNotes as unknown as typeof fetch,
    );
    await expect(api1.refresh(new AbortController().signal)).rejects.toThrow(
      ReviewApiError,
    );
    await expect(
      api1.refresh(new AbortController().signal),
    ).rejects.toMatchObject({
      kind: "malformed",
      status: 200,
      definite: false,
    });

    const fetchMalformedAdd = vi.fn(async () =>
      jsonResponse({ id: "bad" }, 201),
    );
    const api2 = createReviewApi(fetchMalformedAdd as unknown as typeof fetch);
    await expect(
      api2.add(
        { elementIds: ["r1"], body: "hello" },
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({
      kind: "malformed",
      status: 201,
      definite: false,
    });
    expect(fetchMalformedAdd).toHaveBeenCalledTimes(1);

    const fetchMalformedSubmit = vi.fn(async () =>
      jsonResponse({ delivered: "yes" }, 200),
    );
    const api3 = createReviewApi(
      fetchMalformedSubmit as unknown as typeof fetch,
    );
    await expect(
      api3.submit(
        { verdict: "approved", globalNote: "" },
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({
      kind: "malformed",
      status: 200,
      definite: false,
    });
    expect(fetchMalformedSubmit).toHaveBeenCalledTimes(1);

    const fetchUnexpected200Delete = vi.fn(async () =>
      jsonResponse({ ok: true }, 200),
    );
    const api4 = createReviewApi(
      fetchUnexpected200Delete as unknown as typeof fetch,
    );
    await expect(
      api4.remove("n1", new AbortController().signal),
    ).rejects.toMatchObject({
      kind: "unexpected",
      status: 200,
      definite: false,
    });

    const fetch500 = vi.fn(async () => jsonResponse({ error: "boom" }, 500));
    const api5 = createReviewApi(fetch500 as unknown as typeof fetch);
    await expect(
      api5.submit(
        { verdict: "approved", globalNote: "" },
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({
      kind: "unexpected",
      status: 500,
      definite: false,
    });
    expect(fetch500).toHaveBeenCalledTimes(1);
  });

  it("reports network failures as uncertain and preserves signal cancellation without retries", async () => {
    const fetchNetwork = vi.fn(async () => {
      throw new TypeError("Failed to fetch");
    });
    const apiNetwork = createReviewApi(fetchNetwork as unknown as typeof fetch);
    await expect(
      apiNetwork.refresh(new AbortController().signal),
    ).rejects.toMatchObject({
      kind: "network",
      definite: false,
      message: "Failed to fetch",
    });
    expect(fetchNetwork).toHaveBeenCalledTimes(1);

    const controller = new AbortController();
    const fetchAbort = vi.fn(async (_url: string, init?: RequestInit) => {
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener("abort", () => {
          reject(new DOMException("Aborted", "AbortError"));
        });
      });
    });
    const apiAbort = createReviewApi(fetchAbort as unknown as typeof fetch);
    const promise = apiAbort.refresh(controller.signal);
    controller.abort();
    await expect(promise).rejects.toMatchObject({ name: "AbortError" });
    expect(fetchAbort).toHaveBeenCalledTimes(1);

    // Pre-aborted signal never invokes fetch.
    fetchAbort.mockClear();
    await expect(apiAbort.refresh(controller.signal)).rejects.toMatchObject({
      name: "AbortError",
    });
    expect(fetchAbort).not.toHaveBeenCalled();
  });
});
