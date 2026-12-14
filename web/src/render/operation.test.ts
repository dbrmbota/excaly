import { describe, expect, it, vi } from "vitest";
import type { ExportedImage, RenderInput } from "./export";
import { runRender } from "./operation";

const input: RenderInput = {
  scene: { elements: [{ id: "a" }] },
  options: { format: "png", scale: 1, background: "scene" },
};

function image(type = "image/png", width = 800, height = 600): ExportedImage {
  return { blob: new Blob(["bytes"], { type }), width, height };
}

function makeHarness(
  options: {
    inputResponse?: () => Promise<Response>;
    postResponse?: () => Promise<Response>;
    exportResult?: () => Promise<ExportedImage>;
  } = {},
) {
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
  return { fetchMock, exportMock };
}

function posts(fetchMock: ReturnType<typeof vi.fn<typeof fetch>>) {
  return fetchMock.mock.calls.filter(([, init]) => init?.method === "POST");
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

describe("runRender", () => {
  it("fetches encoded input, exports, and posts binary image", async () => {
    const h = makeHarness();
    const controller = new AbortController();

    await runRender("head/less", controller.signal, {
      fetchImpl: h.fetchMock,
      exportImpl: h.exportMock,
    });

    const [getUrl, getInit] = h.fetchMock.mock.calls[0];
    expect(getUrl).toBe("/api/render/head%2Fless/input");
    expect(getInit).toMatchObject({
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      signal: controller.signal,
    });
    expect(h.exportMock).toHaveBeenCalledWith(input);

    const postCalls = posts(h.fetchMock);
    expect(postCalls).toHaveLength(1);
    const [postUrl, postInit] = postCalls[0];
    expect(postUrl).toBe("/api/render/head%2Fless/result");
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

  it("posts fractional SVG dimensions verbatim", async () => {
    const h = makeHarness({
      exportResult: async () => image("image/svg+xml", 123.5, 67.25),
    });

    await runRender("headless", new AbortController().signal, {
      fetchImpl: h.fetchMock,
      exportImpl: h.exportMock,
    });

    expect(posts(h.fetchMock)[0][1]?.headers).toMatchObject({
      "Content-Type": "image/svg+xml",
      "X-Excaly-Width": "123.5",
      "X-Excaly-Height": "67.25",
    });
  });

  it("posts bounded UTF-8 JSON error when export fails", async () => {
    for (const message of [
      "x".repeat(10_000),
      "🙂".repeat(5_000),
      'é"\\\n'.repeat(3_000),
    ]) {
      const h = makeHarness({
        exportResult: async () => {
          throw new Error(message);
        },
      });
      await runRender("headless", new AbortController().signal, {
        fetchImpl: h.fetchMock,
        exportImpl: h.exportMock,
      });

      const body = String(posts(h.fetchMock)[0][1]?.body);
      expect(new TextEncoder().encode(body).length).toBeLessThanOrEqual(4096);
      const parsed = JSON.parse(body) as { error: string };
      expect(parsed.error.endsWith("…")).toBe(true);
      expect(parsed.error.length).toBeGreaterThan(100);
    }
  });

  it("ignores 410 input without exporting or posting", async () => {
    const h = makeHarness({
      inputResponse: async () => new Response(null, { status: 410 }),
    });
    await runRender("headless", new AbortController().signal, {
      fetchImpl: h.fetchMock,
      exportImpl: h.exportMock,
    });

    expect(h.exportMock).not.toHaveBeenCalled();
    expect(posts(h.fetchMock)).toHaveLength(0);
  });

  it("never retries after uncertain or rejected delivery", async () => {
    for (const postResponse of [
      () => Promise.reject(new TypeError("connection reset")),
      () => Promise.resolve(new Response(null, { status: 410 })),
      () => Promise.resolve(new Response(null, { status: 500 })),
    ]) {
      const h = makeHarness({ postResponse });
      await runRender("headless", new AbortController().signal, {
        fetchImpl: h.fetchMock,
        exportImpl: h.exportMock,
      });
      expect(posts(h.fetchMock)).toHaveLength(1);
    }
  });

  it("returns immediately if already aborted and suppresses upload on abort", async () => {
    const preAborted = new AbortController();
    preAborted.abort();
    const h1 = makeHarness();
    await runRender("headless", preAborted.signal, {
      fetchImpl: h1.fetchMock,
      exportImpl: h1.exportMock,
    });
    expect(h1.fetchMock).not.toHaveBeenCalled();

    const gate = deferred<ExportedImage>();
    const duringExport = new AbortController();
    const h2 = makeHarness({ exportResult: () => gate.promise });
    const pending = runRender("headless", duringExport.signal, {
      fetchImpl: h2.fetchMock,
      exportImpl: h2.exportMock,
    });
    await Promise.resolve();
    duringExport.abort();
    gate.resolve(image());
    await pending;

    expect(posts(h2.fetchMock)).toHaveLength(0);
  });
});
