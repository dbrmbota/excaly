import { describe, expect, it, vi } from "vitest";
import type { InvalidFileState, OkFileState } from "@/sync/api";
import { createSyncApiClient } from "@/sync/api";
import { createEventSourceFactory } from "@/test/fakeEventSource";

const scene = { elements: [], appState: {} };

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json; charset=utf-8" },
  });
}

function mockFetch(respond: () => Promise<Response>) {
  return vi.fn<typeof fetch>(async () => respond());
}

describe("createSyncApiClient.getFile", () => {
  it("sends a same-origin no-store GET to /api/file and forwards the signal", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(200, { status: "ok", revision: 1, content: scene }),
    );
    const signal = new AbortController().signal;
    await createSyncApiClient(fetchMock).getFile(signal);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/file");
    expect(init).toMatchObject({
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
    });
    expect(init?.signal).toBe(signal);
  });

  it("returns ok with a positive testDebounceMs", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(200, {
        status: "ok",
        revision: 3,
        content: scene,
        testDebounceMs: 150,
      }),
    );
    await expect(createSyncApiClient(fetchMock).getFile()).resolves.toEqual({
      kind: "ok",
      revision: 3,
      content: scene,
      testDebounceMs: 150,
    });
  });

  it.each([
    ["missing", {}],
    ["zero", { testDebounceMs: 0 }],
    ["non-numeric", { testDebounceMs: "150" }],
  ])(
    "returns ok without testDebounceMs when it is %s",
    async (_label, extra) => {
      const fetchMock = mockFetch(async () =>
        jsonResponse(200, {
          status: "ok",
          revision: 3,
          content: scene,
          ...extra,
        }),
      );
      const result = await createSyncApiClient(fetchMock).getFile();
      expect(result).toEqual({ kind: "ok", revision: 3, content: scene });
      expect(result).not.toHaveProperty("testDebounceMs");
    },
  );

  it("returns invalid with the server error", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(200, {
        status: "invalid",
        revision: 2,
        error: "unexpected token",
      }),
    );
    await expect(createSyncApiClient(fetchMock).getFile()).resolves.toEqual({
      kind: "invalid",
      revision: 2,
      error: "unexpected token",
    });
  });

  it("returns error for a non-200 response", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(500, { error: "failed to read file" }),
    );
    await expect(
      createSyncApiClient(fetchMock).getFile(),
    ).resolves.toMatchObject({
      kind: "error",
      status: 500,
    });
  });

  it("returns error for a malformed JSON body", async () => {
    const fetchMock = mockFetch(
      async () => new Response("not json", { status: 200 }),
    );
    await expect(
      createSyncApiClient(fetchMock).getFile(),
    ).resolves.toMatchObject({
      kind: "error",
    });
  });

  it("returns error on a network failure", async () => {
    const fetchMock = mockFetch(async () => {
      throw new TypeError("Failed to fetch");
    });
    await expect(
      createSyncApiClient(fetchMock).getFile(),
    ).resolves.toMatchObject({
      kind: "error",
      message: expect.stringContaining("Failed to fetch"),
    });
  });

  it("rethrows AbortError when the signal is aborted", async () => {
    const controller = new AbortController();
    controller.abort();
    const fetchMock = mockFetch(async () => {
      throw new DOMException("The operation was aborted.", "AbortError");
    });
    const error = await createSyncApiClient(fetchMock)
      .getFile(controller.signal)
      .catch((caught: unknown) => caught);
    expect((error as Error).name).toBe("AbortError");
  });
});

describe("createSyncApiClient.putFile", () => {
  const request = {
    baseRevision: 2,
    force: false,
    serializedContent: '{"elements":[]}',
  };

  it("sends a same-origin JSON PUT with the baseRevision, force, and content envelope", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(200, { status: "ok", revision: 3 }),
    );
    const signal = new AbortController().signal;
    await createSyncApiClient(fetchMock).putFile(request, signal);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/file");
    expect(init).toMatchObject({ method: "PUT", credentials: "same-origin" });
    expect(init?.signal).toBe(signal);
    expect(new Headers(init?.headers).get("Content-Type")).toBe(
      "application/json",
    );
    expect(init?.body).toBe(
      '{"baseRevision":2,"force":false,"content":{"elements":[]}}',
    );
  });

  it("returns ok with the new revision on 200", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(200, { status: "ok", revision: 3 }),
    );
    await expect(
      createSyncApiClient(fetchMock).putFile(request),
    ).resolves.toEqual({
      kind: "ok",
      revision: 3,
    });
  });

  it("returns conflict with an ok state on 409", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(409, { status: "ok", revision: 4, content: scene }),
    );
    await expect(
      createSyncApiClient(fetchMock).putFile(request),
    ).resolves.toEqual({
      kind: "conflict",
      state: { status: "ok", revision: 4, content: scene },
    });
  });

  it("returns conflict with an invalid state on 409", async () => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(409, { status: "invalid", revision: 4, error: "bad scene" }),
    );
    await expect(
      createSyncApiClient(fetchMock).putFile(request),
    ).resolves.toEqual({
      kind: "conflict",
      state: { status: "invalid", revision: 4, error: "bad scene" },
    });
  });

  it.each([400, 413, 500])("returns error for %i", async (status) => {
    const fetchMock = mockFetch(async () =>
      jsonResponse(status, { error: "rejected" }),
    );
    await expect(
      createSyncApiClient(fetchMock).putFile(request),
    ).resolves.toMatchObject({
      kind: "error",
      status,
    });
  });

  it("returns error on a network failure", async () => {
    const fetchMock = mockFetch(async () => {
      throw new TypeError("Failed to fetch");
    });
    await expect(
      createSyncApiClient(fetchMock).putFile(request),
    ).resolves.toMatchObject({
      kind: "error",
      message: expect.stringContaining("Failed to fetch"),
    });
  });

  it("rethrows AbortError when the signal is aborted", async () => {
    const controller = new AbortController();
    controller.abort();
    const fetchMock = mockFetch(async () => {
      throw new DOMException("The operation was aborted.", "AbortError");
    });
    const error = await createSyncApiClient(fetchMock)
      .putFile(request, controller.signal)
      .catch((caught: unknown) => caught);
    expect((error as Error).name).toBe("AbortError");
  });
});

describe("createSyncApiClient.subscribeEvents", () => {
  function subscribe() {
    const { sources, factory } = createEventSourceFactory();
    const handlers = {
      onOpen: vi.fn<() => void>(),
      onScene: vi.fn<(state: OkFileState) => void>(),
      onInvalid: vi.fn<(state: InvalidFileState) => void>(),
      onError: vi.fn<(event: { closed: boolean }) => void>(),
    };
    const subscription = createSyncApiClient(
      undefined,
      factory,
    ).subscribeEvents(handlers);
    return { sources, handlers, subscription };
  }

  it("connects to /api/events", () => {
    const { sources } = subscribe();
    expect(sources).toHaveLength(1);
    expect(sources[0].url).toBe("/api/events");
  });

  it("dispatches open, scene, and invalid events", () => {
    const { sources, handlers } = subscribe();
    const [source] = sources;

    source.emitOpen();
    source.emitScene({ status: "ok", revision: 3, content: scene });
    source.emitInvalid({ status: "invalid", revision: 4, error: "bad json" });

    expect(handlers.onOpen).toHaveBeenCalledTimes(1);
    expect(handlers.onScene).toHaveBeenCalledWith({
      status: "ok",
      revision: 3,
      content: scene,
    });
    expect(handlers.onInvalid).toHaveBeenCalledWith({
      status: "invalid",
      revision: 4,
      error: "bad json",
    });
  });

  it("ignores malformed JSON and mismatched status payloads", () => {
    const { sources, handlers } = subscribe();
    const [source] = sources;

    source.emitRawScene("not json");
    source.emitScene({ status: "invalid", revision: 1, error: "x" });
    source.emitInvalid({ status: "ok", revision: 1, content: scene });

    expect(handlers.onScene).not.toHaveBeenCalled();
    expect(handlers.onInvalid).not.toHaveBeenCalled();
  });

  it.each([
    [false, false],
    [true, true],
  ])(
    "maps readyState to closed=%s for a stream that is %s",
    (closed, expected) => {
      const { sources, handlers } = subscribe();
      sources[0].emitError(closed);
      expect(handlers.onError).toHaveBeenCalledWith({ closed: expected });
    },
  );

  it("close() removes listeners, suppresses late events, and is idempotent", () => {
    const { sources, handlers, subscription } = subscribe();
    const [source] = sources;
    expect(source.listenerCount("scene")).toBe(1);

    subscription.close();

    expect(source.readyState).toBe(2);
    expect(source.listenerCount("scene")).toBe(0);
    expect(source.listenerCount("open")).toBe(0);
    expect(source.listenerCount("invalid")).toBe(0);
    expect(source.listenerCount("error")).toBe(0);

    source.emitOpen();
    source.emitScene({ status: "ok", revision: 2, content: scene });
    expect(handlers.onOpen).not.toHaveBeenCalled();
    expect(handlers.onScene).not.toHaveBeenCalled();
    expect(() => subscription.close()).not.toThrow();
  });
});
