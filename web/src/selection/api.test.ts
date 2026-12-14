import { describe, expect, it, vi } from "vitest";
import type { SelectionPayload } from "@/selection/api";
import { createSelectionApiClient } from "@/selection/api";

const samplePayload: SelectionPayload = {
  selectedElementIds: ["el-1", "el-2"],
  viewport: { x: 10, y: -20, width: 800, height: 600, zoom: 1.5 },
};

describe("createSelectionApiClient", () => {
  it("sends a same-origin JSON POST to /api/selection with signal", async () => {
    const fetchMock = vi.fn<typeof fetch>(
      async () => new Response(null, { status: 204 }),
    );
    const controller = new AbortController();

    await createSelectionApiClient(fetchMock).postSelection(
      samplePayload,
      controller.signal,
    );

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/selection");
    expect(init).toMatchObject({
      method: "POST",
      credentials: "same-origin",
      signal: controller.signal,
    });
    expect(new Headers(init?.headers).get("Content-Type")).toBe(
      "application/json",
    );
    expect(JSON.parse(String(init?.body))).toEqual(samplePayload);
  });

  it("ignores non-2xx HTTP responses, network errors, and aborts silently", async () => {
    const serverErrFetch = vi.fn<typeof fetch>(
      async () => new Response("bad", { status: 500 }),
    );
    await expect(
      createSelectionApiClient(serverErrFetch).postSelection(samplePayload),
    ).resolves.toBeUndefined();

    const networkErrFetch = vi.fn<typeof fetch>(async () => {
      throw new TypeError("Failed to fetch");
    });
    await expect(
      createSelectionApiClient(networkErrFetch).postSelection(samplePayload),
    ).resolves.toBeUndefined();

    const abortErrFetch = vi.fn<typeof fetch>(async () => {
      throw new DOMException("Aborted", "AbortError");
    });
    await expect(
      createSelectionApiClient(abortErrFetch).postSelection(samplePayload),
    ).resolves.toBeUndefined();
  });
});
