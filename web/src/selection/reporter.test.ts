import type { AppState } from "@excalidraw/excalidraw/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { SelectionApiClient, SelectionPayload } from "@/selection/api";
import {
  DEFAULT_SELECTION_DEBOUNCE_MS,
  extractSelectionPayload,
  SelectionReporter,
} from "@/selection/reporter";

function makeAppState(overrides: Partial<AppState> = {}): Partial<AppState> {
  return {
    selectedElementIds: {},
    scrollX: 0,
    scrollY: 0,
    width: 1200,
    height: 800,
    zoom: { value: 1 as AppState["zoom"]["value"] },
    ...overrides,
  };
}

describe("extractSelectionPayload", () => {
  it("extracts sorted selectedElementIds and computes rounded scene viewport", () => {
    const payload = extractSelectionPayload(
      makeAppState({
        selectedElementIds: {
          "b-2": true,
          "a-1": true,
          "ignored-false": false as never,
          "": true,
        },
        scrollX: -120.4,
        scrollY: 40.6,
        width: 1000,
        height: 500,
        zoom: { value: 1.2549 as AppState["zoom"]["value"] },
      }),
    );

    expect(payload).toEqual({
      selectedElementIds: ["a-1", "b-2"],
      viewport: {
        x: 120,
        y: -41,
        width: 797,
        height: 398,
        zoom: 1.255,
      },
    });
  });

  it("normalizes -0 to +0 in viewport fields", () => {
    const payload = extractSelectionPayload(
      makeAppState({ scrollX: 0, scrollY: 0, width: 0, height: 0 }),
    );
    expect(payload.viewport).toEqual({
      x: 0,
      y: 0,
      width: 0,
      height: 0,
      zoom: 1,
    });
    expect(Object.is(payload.viewport?.x, -0)).toBe(false);
    expect(Object.is(payload.viewport?.y, -0)).toBe(false);
  });

  it.each([
    ["missing width", { width: undefined }],
    ["missing height", { height: undefined }],
    ["negative width", { width: -1 }],
    ["negative height", { height: -10 }],
    ["zero zoom", { zoom: { value: 0 as AppState["zoom"]["value"] } }],
    ["negative zoom", { zoom: { value: -1 as AppState["zoom"]["value"] } }],
    [
      "tiny zoom rounding to 0",
      { zoom: { value: 0.0001 as AppState["zoom"]["value"] } },
    ],
    ["NaN scrollX", { scrollX: Number.NaN }],
    ["Infinite scrollY", { scrollY: Number.POSITIVE_INFINITY }],
  ])("returns viewport: null when %s", (_label, overrides) => {
    const payload = extractSelectionPayload(makeAppState(overrides));
    expect(payload.viewport).toBeNull();
  });
});

describe("SelectionReporter", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  function createMockApi() {
    const calls: { payload: SelectionPayload; signal?: AbortSignal }[] = [];
    const postSelection = vi.fn<SelectionApiClient["postSelection"]>(
      async (payload, signal) => {
        calls.push({ payload, signal });
      },
    );
    return { api: { postSelection }, calls };
  }

  it("debounces rapid updates at 150ms and deduplicates identical states", async () => {
    vi.useFakeTimers();
    const { api, calls } = createMockApi();
    const reporter = new SelectionReporter(api);

    reporter.report(makeAppState({ selectedElementIds: { a: true } }));
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS - 10);
    expect(calls).toHaveLength(0);

    reporter.report(makeAppState({ selectedElementIds: { b: true } }));
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS - 10);
    expect(calls).toHaveLength(0);

    await vi.advanceTimersByTimeAsync(10);
    expect(calls).toHaveLength(1);
    expect(calls[0].payload.selectedElementIds).toEqual(["b"]);

    // Identical state is deduplicated.
    reporter.report(makeAppState({ selectedElementIds: { b: true } }));
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    expect(calls).toHaveLength(1);
  });

  it("cancels pending update if state reverts to lastSentKey before debounce expires", async () => {
    vi.useFakeTimers();
    const { api, calls } = createMockApi();
    const reporter = new SelectionReporter(api);

    const stateA = makeAppState({ selectedElementIds: { a: true } });
    const stateB = makeAppState({ selectedElementIds: { b: true } });

    reporter.report(stateA);
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    expect(calls).toHaveLength(1);

    reporter.report(stateB);
    await vi.advanceTimersByTimeAsync(50);
    reporter.report(stateA);
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    expect(calls).toHaveLength(1);
  });

  it("aborts superseded in-flight request when a newer update fires", async () => {
    vi.useFakeTimers();
    const signals: (AbortSignal | undefined)[] = [];
    const postSelection = vi.fn<SelectionApiClient["postSelection"]>(
      (_payload, signal) => {
        signals.push(signal);
        return new Promise(() => {});
      },
    );
    const reporter = new SelectionReporter({ postSelection });

    reporter.report(makeAppState({ selectedElementIds: { a: true } }));
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    expect(signals).toHaveLength(1);
    expect(signals[0]?.aborted).toBe(false);

    reporter.report(makeAppState({ selectedElementIds: { b: true } }));
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    expect(signals).toHaveLength(2);
    expect(signals[0]?.aborted).toBe(true);
    expect(signals[1]?.aborted).toBe(false);
  });

  it("cancels pending & in-flight on deactivate and works after StrictMode reactivate", async () => {
    vi.useFakeTimers();
    const signals: (AbortSignal | undefined)[] = [];
    const postSelection = vi.fn<SelectionApiClient["postSelection"]>(
      (_payload, signal) => {
        signals.push(signal);
        return new Promise(() => {});
      },
    );
    const reporter = new SelectionReporter({ postSelection });

    // Mount 1 -> StrictMode unmount -> remount.
    reporter.activate();
    reporter.report(makeAppState({ selectedElementIds: { a: true } }));
    reporter.deactivate();
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    expect(signals).toHaveLength(0);

    reporter.activate();
    reporter.report(makeAppState({ selectedElementIds: { a: true } }));
    await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    expect(signals).toHaveLength(1);
    expect(signals[0]?.aborted).toBe(false);

    // Real unmount aborts in-flight request.
    reporter.deactivate();
    expect(signals[0]?.aborted).toBe(true);
  });
});
