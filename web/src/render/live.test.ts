import { describe, expect, it, vi } from "vitest";
import type { ExportedImage, RenderInput } from "./export";
import { createLiveRenderHandler } from "./live";

const input: RenderInput = {
  scene: { elements: [{ id: "a" }] },
  options: { format: "png", scale: 1, background: "scene" },
};

function image(type = "image/png", width = 800, height = 600): ExportedImage {
  return { blob: new Blob(["bytes"], { type }), width, height };
}

interface Harness {
  readonly handler: ReturnType<typeof createLiveRenderHandler>;
  readonly fetchMock: ReturnType<typeof vi.fn<typeof fetch>>;
  readonly exportMock: ReturnType<
    typeof vi.fn<(input: RenderInput) => Promise<ExportedImage>>
  >;
}

function harness(
  options: {
    inputResponse?: () => Promise<Response>;
    postResponse?: () => Promise<Response>;
    exportResult?: () => Promise<ExportedImage>;
  } = {},
): Harness {
  const fetchMock = vi.fn<typeof fetch>(async (_url, init) => {
    if (init?.method === "GET") {
      return (
        options.inputResponse?.() ??
        new Response(JSON.stringify(input), { status: 200 })
      );
    }
    return options.postResponse?.() ?? new Response(null, { status: 204 });
  });
  const exportMock = vi.fn(options.exportResult ?? (async () => image()));
  const handler = createLiveRenderHandler({
    fetchImpl: fetchMock,
    exportImpl: exportMock,
  });
  return { handler, fetchMock, exportMock };
}

function posts(h: Harness) {
  return h.fetchMock.mock.calls.filter(([, init]) => init?.method === "POST");
}

async function settle(): Promise<void> {
  for (let i = 0; i < 10; i += 1) {
    await Promise.resolve();
  }
  await new Promise((resolve) => setTimeout(resolve, 0));
}

function deferred<T>() {
  let resolve: (value: T) => void = () => {};
  let reject: (reason: unknown) => void = () => {};
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("createLiveRenderHandler success", () => {
  it("fetches the pinned input, exports it and posts the binary image", async () => {
    const h = harness();
    const controller = new AbortController();

    h.handler("req/1", controller.signal);
    await settle();

    const [getUrl, getInit] = h.fetchMock.mock.calls[0];
    expect(getUrl).toBe("/api/render/req%2F1/input");
    expect(getInit).toMatchObject({
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      signal: controller.signal,
    });
    expect(h.exportMock).toHaveBeenCalledWith(input);

    expect(posts(h)).toHaveLength(1);
    const [postUrl, postInit] = posts(h)[0];
    expect(postUrl).toBe("/api/render/req%2F1/result");
    expect(postInit).toMatchObject({
      method: "POST",
      credentials: "same-origin",
      signal: controller.signal,
      headers: {
        "Content-Type": "image/png",
        "X-Excaly-Width": "800",
        "X-Excaly-Height": "600",
      },
    });
    expect(postInit?.body).toBeInstanceOf(Blob);
  });

  it("sends fractional SVG dimensions verbatim", async () => {
    const h = harness({
      exportResult: async () => image("image/svg+xml", 123.5, 67.25),
    });
    h.handler("r", new AbortController().signal);
    await settle();

    expect(posts(h)[0][1]?.headers).toMatchObject({
      "Content-Type": "image/svg+xml",
      "X-Excaly-Width": "123.5",
      "X-Excaly-Height": "67.25",
    });
  });
});

describe("createLiveRenderHandler failures", () => {
  it("posts a JSON error when export fails", async () => {
    const h = harness({
      exportResult: async () => {
        throw new Error("frame not found");
      },
    });
    h.handler("r", new AbortController().signal);
    await settle();

    expect(posts(h)).toHaveLength(1);
    const [, init] = posts(h)[0];
    expect(init?.headers).toEqual({ "Content-Type": "application/json" });
    expect(JSON.parse(String(init?.body))).toEqual({
      error: "frame not found",
    });
  });

  it("stringifies non-Error failures and fills an empty message", async () => {
    for (const [thrown, expected] of [
      ["boom", "boom"],
      [new Error(""), "render failed"],
    ] as const) {
      const h = harness({
        exportResult: async () => {
          throw thrown;
        },
      });
      h.handler("r", new AbortController().signal);
      await settle();
      expect(JSON.parse(String(posts(h)[0][1]?.body))).toEqual({
        error: expected,
      });
    }
  });

  it("keeps the encoded error body within 4 KiB without splitting characters", async () => {
    for (const message of [
      "x".repeat(10_000),
      "🙂".repeat(5_000),
      'é"\\\n'.repeat(3_000),
    ]) {
      const h = harness({
        exportResult: async () => {
          throw new Error(message);
        },
      });
      h.handler("r", new AbortController().signal);
      await settle();

      const body = String(posts(h)[0][1]?.body);
      expect(new TextEncoder().encode(body).length).toBeLessThanOrEqual(4096);
      const parsed = JSON.parse(body) as { error: string };
      expect(parsed.error.endsWith("…")).toBe(true);
      expect(parsed.error.length).toBeGreaterThan(100);
    }
  });

  it("leaves a message that already fits untouched", async () => {
    const message = "y".repeat(4000);
    const h = harness({
      exportResult: async () => {
        throw new Error(message);
      },
    });
    h.handler("r", new AbortController().signal);
    await settle();
    expect(JSON.parse(String(posts(h)[0][1]?.body))).toEqual({
      error: message,
    });
  });

  it("ignores a 410 input without exporting or posting", async () => {
    const h = harness({
      inputResponse: async () => new Response(null, { status: 410 }),
    });
    h.handler("r", new AbortController().signal);
    await settle();

    expect(h.exportMock).not.toHaveBeenCalled();
    expect(posts(h)).toHaveLength(0);
  });

  it.each([
    ["server error", () => Promise.resolve(new Response("x", { status: 500 }))],
    ["not json", () => Promise.resolve(new Response("nope", { status: 200 }))],
    [
      "wrong shape",
      () =>
        Promise.resolve(
          new Response(JSON.stringify({ scene: [] }), { status: 200 }),
        ),
    ],
    [
      "bad options",
      () =>
        Promise.resolve(
          new Response(
            JSON.stringify({
              scene: {},
              options: { format: "jpg", scale: 1, background: "scene" },
            }),
            { status: 200 },
          ),
        ),
    ],
    ["network failure", () => Promise.reject(new TypeError("offline"))],
  ])("reports an unusable input: %s", async (_name, inputResponse) => {
    const h = harness({ inputResponse });
    h.handler("r", new AbortController().signal);
    await settle();

    expect(h.exportMock).not.toHaveBeenCalled();
    expect(posts(h)).toHaveLength(1);
    expect(JSON.parse(String(posts(h)[0][1]?.body)).error).toEqual(
      expect.any(String),
    );
  });

  it("never re-sends after an uncertain or rejected delivery", async () => {
    for (const postResponse of [
      () => Promise.reject(new TypeError("connection reset")),
      () => Promise.resolve(new Response(null, { status: 410 })),
      () => Promise.resolve(new Response(null, { status: 500 })),
    ]) {
      const h = harness({ postResponse });
      h.handler("r", new AbortController().signal);
      await settle();
      expect(posts(h)).toHaveLength(1);
    }
  });

  it("ignores a duplicate notification for a request that is still running", async () => {
    const gate = deferred<ExportedImage>();
    const h = harness({ exportResult: () => gate.promise });
    const { signal } = new AbortController();

    h.handler("r", signal);
    await settle();
    h.handler("r", signal);
    await settle();
    gate.resolve(image());
    await settle();

    expect(h.exportMock).toHaveBeenCalledTimes(1);
    expect(posts(h)).toHaveLength(1);
  });
});

describe("createLiveRenderHandler teardown", () => {
  it("does nothing for an already aborted signal", async () => {
    const h = harness();
    const controller = new AbortController();
    controller.abort();
    h.handler("r", controller.signal);
    await settle();
    expect(h.fetchMock).not.toHaveBeenCalled();
  });

  it("ignores an abort while the input is loading", async () => {
    const gate = deferred<Response>();
    const controller = new AbortController();
    const h = harness({ inputResponse: () => gate.promise });

    h.handler("r", controller.signal);
    await settle();
    controller.abort();
    gate.reject(new DOMException("aborted", "AbortError"));
    await settle();

    expect(h.exportMock).not.toHaveBeenCalled();
    expect(posts(h)).toHaveLength(0);
  });

  it("suppresses the upload when teardown happens while the SDK is still exporting", async () => {
    const gate = deferred<ExportedImage>();
    const controller = new AbortController();
    const h = harness({ exportResult: () => gate.promise });

    h.handler("r", controller.signal);
    await settle();
    controller.abort();
    gate.resolve(image());
    await settle();

    expect(posts(h)).toHaveLength(0);
  });

  it("suppresses the error report when teardown happens before export fails", async () => {
    const gate = deferred<ExportedImage>();
    const controller = new AbortController();
    const h = harness({ exportResult: () => gate.promise });

    h.handler("r", controller.signal);
    await settle();
    controller.abort();
    gate.reject(new Error("late failure"));
    await settle();

    expect(posts(h)).toHaveLength(0);
  });

  it("allows a later request after an earlier one was torn down", async () => {
    const gate = deferred<ExportedImage>();
    const first = new AbortController();
    let call = 0;
    const h = harness({
      exportResult: () => {
        call += 1;
        return call === 1 ? gate.promise : Promise.resolve(image());
      },
    });

    h.handler("r1", first.signal);
    await settle();
    first.abort();
    gate.resolve(image());
    await settle();
    h.handler("r2", new AbortController().signal);
    await settle();

    expect(posts(h)).toHaveLength(1);
    expect(posts(h)[0][0]).toBe("/api/render/r2/result");
  });
});
