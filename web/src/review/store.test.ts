import type { ExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import { describe, expect, it, vi } from "vitest";
import { ReviewApiError } from "@/review/api";
import type { ReviewCanvasAdapter } from "@/review/canvas";
import { createReviewStore } from "@/review/store";
import type { Note, ReviewApi } from "@/review/types";

const note1: Note = {
  id: "n1",
  elementIds: ["r1"],
  body: "First note",
  createdAt: "2026-01-01T00:00:00Z",
};

const note2: Note = {
  id: "n2",
  elementIds: ["r2", "r3"],
  body: "Second note",
  createdAt: "2026-01-01T00:01:00Z",
};

function deferred<T>() {
  let resolve: (value: T) => void = () => {};
  let reject: (reason?: unknown) => void = () => {};
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function createRefreshMock() {
  return vi.fn<ReviewApi["refresh"]>();
}

describe("ReviewStore", () => {
  it("does not fetch on construction and distinguishes loading from a valid empty list", () => {
    const refresh = createRefreshMock();
    const store = createReviewStore({ api: { refresh } });
    const listener = vi.fn();
    store.subscribe(listener);

    expect(refresh).not.toHaveBeenCalled();
    const initial = store.getSnapshot();
    expect(store.getSnapshot()).toBe(initial);
    expect(initial).toEqual({
      notes: null,
      freshness: "loading",
      connection: "connecting",
      error: null,
      refreshing: false,
      selectedIds: [],
      targetLabels: new Map(),
      focusedNote: null,
      focusNotice: null,
      confirmingDeleteId: null,
      mode: "list",
      noteDraft: null,
      verdictDraft: { verdict: null, globalNote: "" },
      verdictSubmit: null,
      verdictListChangedNotice: null,
      composeFocusTick: 0,
      mutation: null,
      mutationNotice: null,
    });

    store.onOpen();
    expect(store.getSnapshot().connection).toBe("open");
    expect(store.getSnapshot().notes).toBeNull();
    expect(store.getSnapshot().freshness).toBe("loading");
    expect(listener).toHaveBeenCalledTimes(1);

    store.onNotes(JSON.stringify({ notes: [] }));
    expect(store.getSnapshot().notes).toEqual([]);
    expect(store.getSnapshot().freshness).toBe("ready");
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it("replaces the list fully including CLI clears and notifies only on meaningful changes", () => {
    const store = createReviewStore();
    const listener = vi.fn();
    const unsubscribe = store.subscribe(listener);

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1, note2] }));
    const readySnapshot = store.getSnapshot();
    expect(readySnapshot.notes).toEqual([note1, note2]);
    expect(listener).toHaveBeenCalledTimes(2);

    store.onNotes(JSON.stringify({ notes: [note1, note2] }));
    expect(store.getSnapshot()).toBe(readySnapshot);
    expect(listener).toHaveBeenCalledTimes(2);

    store.onNotes(JSON.stringify({ notes: [note2] }));
    expect(store.getSnapshot().notes).toEqual([note2]);
    expect(listener).toHaveBeenCalledTimes(3);

    store.onNotes(JSON.stringify({ notes: [] }));
    expect(store.getSnapshot().notes).toEqual([]);
    expect(store.getSnapshot().freshness).toBe("ready");
    expect(listener).toHaveBeenCalledTimes(4);

    unsubscribe();
    store.onNotes(JSON.stringify({ notes: [note1] }));
    expect(listener).toHaveBeenCalledTimes(4);
  });

  it("keeps last good notes as stale on malformed frames, error frames, disconnect, and reconnect until next snapshot", () => {
    const store = createReviewStore();
    const listener = vi.fn();
    store.subscribe(listener);

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1] }));

    store.onNotes("{not json");
    expect(store.getSnapshot()).toMatchObject({
      notes: [note1],
      freshness: "stale",
      connection: "open",
    });
    expect(store.getSnapshot().error).toBeTruthy();

    store.onNotes(JSON.stringify({ error: "notes unavailable" }));
    expect(store.getSnapshot()).toMatchObject({
      notes: [note1],
      freshness: "stale",
      error: "notes unavailable",
    });

    store.onError({ closed: false });
    const reconnecting = store.getSnapshot();
    expect(reconnecting).toMatchObject({
      notes: [note1],
      freshness: "stale",
      connection: "reconnecting",
    });

    const callsBeforeDup = listener.mock.calls.length;
    store.onError({ closed: false });
    expect(store.getSnapshot()).toBe(reconnecting);
    expect(listener).toHaveBeenCalledTimes(callsBeforeDup);

    store.onOpen();
    expect(store.getSnapshot()).toMatchObject({
      notes: [note1],
      freshness: "stale",
      connection: "open",
      error: null,
    });

    store.onNotes(JSON.stringify({ notes: [] }));
    expect(store.getSnapshot()).toMatchObject({
      notes: [],
      freshness: "ready",
      connection: "open",
      error: null,
    });
  });

  it("explains reload and draft loss on terminal closure while preserving last good data", () => {
    const store = createReviewStore();
    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1] }));

    store.onError({ closed: true });
    const snap = store.getSnapshot();
    expect(snap.connection).toBe("closed");
    expect(snap.freshness).toBe("stale");
    expect(snap.notes).toEqual([note1]);
    expect(snap.error).toMatch(/reload/i);
    expect(snap.error).toMatch(/draft/i);
  });

  it("recovers via explicit refresh only on a live connection and discards stale completions", async () => {
    const refresh = createRefreshMock();
    const store = createReviewStore({ api: { refresh } });

    expect(await store.refresh()).toBe(false);
    expect(refresh).not.toHaveBeenCalled();

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1] }));
    store.onNotes(JSON.stringify({ error: "notes unavailable" }));

    const first = deferred<readonly Note[]>();
    const second = deferred<readonly Note[]>();
    refresh
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);

    const p1 = store.refresh();
    expect(store.getSnapshot().refreshing).toBe(true);
    const signal1 = refresh.mock.calls[0][0];

    const p2 = store.refresh();
    expect(signal1.aborted).toBe(true);
    first.resolve([note1]);
    expect(await p1).toBe(false);
    expect(store.getSnapshot().freshness).toBe("stale");

    second.resolve([note2]);
    expect(await p2).toBe(true);
    expect(store.getSnapshot()).toMatchObject({
      notes: [note2],
      freshness: "ready",
      error: null,
      refreshing: false,
    });
  });

  it("ignores refresh completions superseded by SSE frames, disconnects, reconnects, or dispose", async () => {
    const refresh = createRefreshMock();
    const store = createReviewStore({ api: { refresh } });
    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1] }));

    // Superseded by an intervening valid SSE frame.
    const d1 = deferred<readonly Note[]>();
    refresh.mockReturnValueOnce(d1.promise);
    const p1 = store.refresh();
    store.onNotes(JSON.stringify({ notes: [note2] }));
    d1.resolve([note1]);
    expect(await p1).toBe(false);
    expect(store.getSnapshot().notes).toEqual([note2]);
    expect(store.getSnapshot().freshness).toBe("ready");

    // Superseded by an intervening error frame (failed read must not clobber).
    const d2 = deferred<readonly Note[]>();
    refresh.mockReturnValueOnce(d2.promise);
    const p2 = store.refresh();
    store.onNotes(JSON.stringify({ error: "boom" }));
    d2.resolve([note1]);
    expect(await p2).toBe(false);
    expect(store.getSnapshot().freshness).toBe("stale");
    expect(store.getSnapshot().notes).toEqual([note2]);

    // Superseded by disconnect + reconnect.
    const d3 = deferred<readonly Note[]>();
    refresh.mockReturnValueOnce(d3.promise);
    const p3 = store.refresh();
    store.onError({ closed: false });
    store.onOpen();
    d3.resolve([note1]);
    expect(await p3).toBe(false);
    expect(store.getSnapshot().freshness).toBe("stale");

    // Failed refresh keeps last good notes as stale without clearing.
    refresh.mockRejectedValueOnce(new Error("503 unavailable"));
    expect(await store.refresh()).toBe(false);
    expect(store.getSnapshot()).toMatchObject({
      notes: [note2],
      freshness: "stale",
      error: "503 unavailable",
      refreshing: false,
    });

    // Superseded by dispose.
    const d4 = deferred<readonly Note[]>();
    refresh.mockReturnValueOnce(d4.promise);
    const p4 = store.refresh();
    const signal4 = refresh.mock.calls[refresh.mock.calls.length - 1][0];
    store.dispose();
    expect(signal4.aborted).toBe(true);
    d4.resolve([note1]);
    expect(await p4).toBe(false);
    expect(store.getSnapshot().notes).toEqual([note2]);
  });

  it("recomputes projections on scene/reopen changes, skips viewport-only work, and clears stale focus state", () => {
    const describe = vi.fn<ReviewCanvasAdapter["describe"]>(() => {
      return new Map([
        ["r1", { type: "rectangle", label: "Auth" }],
        ["r2", { type: "rectangle", label: "DB" }],
      ]);
    });
    const focus = vi.fn<ReviewCanvasAdapter["focus"]>(() => ({
      focused: ["r1"],
      missing: [],
    }));
    const setNotesOpen = vi.fn();
    let currentSelected: string[] = [];
    const store = createReviewStore({
      canvas: {
        describe,
        focus,
        setNotesOpen,
        selectedIds: () => currentSelected,
        showSelectionHint: vi.fn(),
      },
    });

    const el1 = {
      id: "r1",
      type: "rectangle",
      version: 1,
      versionNonce: 10,
      isDeleted: false,
    } as unknown as ExcalidrawElement;
    const el2 = {
      id: "r2",
      type: "rectangle",
      version: 1,
      versionNonce: 20,
      isDeleted: false,
    } as unknown as ExcalidrawElement;

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1] }));
    expect(store.getSnapshot().targetLabels.get("r1")).toEqual({
      type: "rectangle",
      label: "Auth",
    });

    const describeCallsAfterLoad = describe.mock.calls.length;
    store.syncScene([el1, el2], { selectedElementIds: {} });
    const callsAfterFirstSync = describe.mock.calls.length;
    expect(callsAfterFirstSync).toBe(describeCallsAfterLoad + 1);

    // New array reference with identical element versions (viewport pan/zoom): no recompute.
    store.syncScene([el1, el2], { selectedElementIds: {} });
    expect(describe.mock.calls.length).toBe(callsAfterFirstSync);

    // Focus note1 -> active.
    store.focusNote("n1", { closeOverlay: true });
    expect(store.getSnapshot().focusedNote).toEqual({
      noteId: "n1",
      targetIds: ["r1"],
    });
    expect(setNotesOpen).toHaveBeenCalledWith(false);

    // Same selection echoed back from Excalidraw onChange preserves active state.
    store.syncScene([el1, el2], { selectedElementIds: { r1: true } });
    expect(store.getSnapshot().focusedNote?.noteId).toBe("n1");

    // Selecting another element clears stale focus indication.
    store.syncScene([el1, el2], { selectedElementIds: { r2: true } });
    expect(store.getSnapshot().focusedNote).toBeNull();

    // Focus again, then delete r1 in scene -> clears focus & updates labels.
    describe.mockReturnValue(
      new Map([["r2", { type: "rectangle", label: "DB" }]]),
    );
    store.focusNote("n1");
    expect(store.getSnapshot().focusedNote?.noteId).toBe("n1");
    const deletedEl1 = {
      ...el1,
      version: 2,
      versionNonce: 11,
      isDeleted: true,
    };
    store.syncScene([deletedEl1, el2], { selectedElementIds: { r1: true } });
    expect(store.getSnapshot().targetLabels.has("r1")).toBe(false);
    expect(store.getSnapshot().focusedNote).toBeNull();

    // Reopen recomputes projections from live canvas.
    currentSelected = ["r2"];
    describe.mockReturnValue(
      new Map([["r1", { type: "rectangle", label: "Auth v2" }]]),
    );
    store.refreshTargets();
    expect(store.getSnapshot().targetLabels.get("r1")?.label).toBe("Auth v2");
  });

  it("reconciles confirmed delete across SSE before/after acknowledgement, coalescing, and double clicks", async () => {
    const removeDeferred1 = deferred<void>();
    const removeDeferred2 = deferred<void>();
    const remove = vi
      .fn<ReviewApi["remove"]>()
      .mockReturnValueOnce(removeDeferred1.promise)
      .mockReturnValueOnce(removeDeferred2.promise);
    const refresh = vi.fn<ReviewApi["refresh"]>();
    const store = createReviewStore({ api: { remove, refresh } });

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1, note2] }));

    // Case 1: 204 settles BEFORE SSE frame -> list unchanged, updating state, blocks second delete.
    store.requestDelete("n1");
    expect(store.getSnapshot().confirmingDeleteId).toBe("n1");
    const p1 = store.confirmDelete("n1");
    const p1Dup = store.confirmDelete("n1");
    expect(await p1Dup).toBe(false);
    expect(remove).toHaveBeenCalledTimes(1);
    expect(store.getSnapshot().confirmingDeleteId).toBeNull();
    expect(store.getSnapshot().mutation?.phase).toBe("pending");

    // Requesting another delete while pending is blocked.
    store.requestDelete("n2");
    expect(store.getSnapshot().confirmingDeleteId).toBeNull();

    removeDeferred1.resolve(undefined);
    expect(await p1).toBe(true);
    // List is never derived from acknowledgement.
    expect(store.getSnapshot().notes).toEqual([note1, note2]);
    expect(store.getSnapshot().mutation?.phase).toBe("updating");

    // Still blocked while unreflected.
    store.requestDelete("n2");
    expect(store.getSnapshot().confirmingDeleteId).toBeNull();

    // SSE frame arrives without n1 -> guard releases.
    store.onNotes(JSON.stringify({ notes: [note2] }));
    expect(store.getSnapshot().notes).toEqual([note2]);
    expect(store.getSnapshot().mutation).toBeNull();

    // Case 2: SSE coalesced frame removes n2 BEFORE 204 settles -> guard releases on ack.
    store.requestDelete("n2");
    const p2 = store.confirmDelete("n2");
    store.onNotes(JSON.stringify({ notes: [note1] }));
    removeDeferred2.resolve(undefined);
    expect(await p2).toBe(true);
    expect(store.getSnapshot().notes).toEqual([note1]);
    expect(store.getSnapshot().mutation).toBeNull();
  });

  it("handles 404, 503 stale transition, uncertain delete reconciliation, and refresh discrepancies", async () => {
    const remove = vi.fn<ReviewApi["remove"]>();
    const refresh = vi.fn<ReviewApi["refresh"]>();
    const store = createReviewStore({ api: { remove, refresh } });

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1, note2] }));

    // 404 while note still in snapshot -> updating until reconciled.
    remove.mockRejectedValueOnce(
      new ReviewApiError({
        kind: "not_found",
        status: 404,
        definite: true,
        message: "note not found",
      }),
    );
    store.requestDelete("n1");
    expect(await store.confirmDelete("n1")).toBe(false);
    expect(store.getSnapshot().mutation?.phase).toBe("updating");
    refresh.mockResolvedValueOnce([note2]);
    expect(await store.refresh()).toBe(true);
    expect(store.getSnapshot().mutation).toBeNull();
    expect(store.getSnapshot().notes).toEqual([note2]);

    // 503 -> releases lock, marks stale, blocks further writes until ready.
    remove.mockRejectedValueOnce(
      new ReviewApiError({
        kind: "unavailable",
        status: 503,
        definite: true,
        message: "notes unavailable",
      }),
    );
    store.requestDelete("n2");
    expect(await store.confirmDelete("n2")).toBe(false);
    expect(store.getSnapshot().freshness).toBe("stale");
    expect(store.getSnapshot().mutation).toBeNull();
    expect(store.getSnapshot().mutationNotice?.tone).toBe("danger");
    store.requestDelete("n2");
    expect(store.getSnapshot().confirmingDeleteId).toBeNull();

    // Recover readiness via SSE.
    store.onNotes(JSON.stringify({ notes: [note2] }));
    expect(store.getSnapshot().freshness).toBe("ready");

    // Uncertain network failure -> reconcile required, blocks until explicit refresh.
    remove.mockRejectedValueOnce(
      new ReviewApiError({
        kind: "network",
        definite: false,
        message: "Failed to fetch",
      }),
    );
    expect(await store.confirmDelete("n2")).toBe(false);
    expect(store.getSnapshot().mutation?.phase).toBe("reconcile");
    store.requestDelete("n2");
    expect(store.getSnapshot().confirmingDeleteId).toBeNull();

    // Refresh shows n2 is still present -> releases guard and explains discrepancy.
    refresh.mockResolvedValueOnce([note2]);
    expect(await store.refresh()).toBe(true);
    expect(store.getSnapshot().mutation).toBeNull();
    expect(store.getSnapshot().mutationNotice).toMatchObject({
      tone: "warning",
      message: expect.stringContaining("still present"),
    });
  });

  it("auto-dismisses delete confirmation on external removal, ignores stale refresh vs SSE error, and aborts on teardown", async () => {
    const refreshDeferred = deferred<readonly Note[]>();
    const removeDeferred = deferred<void>();
    let observedSignal: AbortSignal | undefined;
    const refresh = vi.fn<ReviewApi["refresh"]>(() => refreshDeferred.promise);
    const remove = vi.fn<ReviewApi["remove"]>((_id, signal) => {
      observedSignal = signal;
      return removeDeferred.promise;
    });
    const store = createReviewStore({ api: { refresh, remove } });

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1, note2] }));

    // External SSE removal clears delete confirmation for n1.
    store.requestDelete("n1");
    expect(store.getSnapshot().confirmingDeleteId).toBe("n1");
    store.onNotes(JSON.stringify({ notes: [note2] }));
    expect(store.getSnapshot().confirmingDeleteId).toBeNull();

    // Refresh losing to intervening SSE error frame is ignored.
    store.onNotes(JSON.stringify({ error: "notes unavailable" }));
    const refreshPromise = store.refresh();
    store.onNotes(JSON.stringify({ error: "newer error" }));
    refreshDeferred.resolve([note1]);
    expect(await refreshPromise).toBe(false);
    expect(store.getSnapshot().notes).toEqual([note2]);
    expect(store.getSnapshot().error).toBe("newer error");

    // Teardown aborts pending delete and ignores late resolution.
    store.onNotes(JSON.stringify({ notes: [note2] }));
    const deletePromise = store.confirmDelete("n2");
    expect(observedSignal?.aborted).toBe(false);
    const listener = vi.fn();
    store.subscribe(listener);
    store.dispose();
    expect(observedSignal?.aborted).toBe(true);
    removeDeferred.resolve(undefined);
    expect(await deletePromise).toBe(false);
    expect(listener).not.toHaveBeenCalled();
  });

  it("pins selected targets, resumes drafts, shows hint when empty, and requires reconfirmation for exact missing sets", async () => {
    let selected: string[] = [];
    const liveIds = new Set(["r1", "r2"]);
    const showSelectionHint = vi.fn();
    const setNotesOpen = vi.fn();
    const add = vi.fn<ReviewApi["add"]>();
    const store = createReviewStore({
      api: { add },
      canvas: {
        selectedIds: () => selected,
        describe: (ids) => {
          const map = new Map();
          for (const id of ids) {
            if (liveIds.has(id)) {
              map.set(id, { type: "rectangle", label: id.toUpperCase() });
            }
          }
          return map;
        },
        focus: () => ({ focused: [], missing: [] }),
        setNotesOpen,
        showSelectionHint,
      },
    });

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [] }));

    // Empty selection + no draft -> N shows selection toast without opening drawer.
    expect(store.startCompose({ fromShortcut: true })).toBe(false);
    expect(showSelectionHint).toHaveBeenCalledTimes(1);
    expect(setNotesOpen).not.toHaveBeenCalled();

    // Select r1 & r2 -> pin copy -> subsequent selection change never retargets.
    selected = ["r1", "r2"];
    expect(store.startCompose({ fromShortcut: true })).toBe(true);
    expect(setNotesOpen).toHaveBeenCalledWith(true);
    expect(store.getSnapshot().noteDraft?.elementIds).toEqual(["r1", "r2"]);
    selected = ["r3"];
    expect(store.getSnapshot().noteDraft?.elementIds).toEqual(["r1", "r2"]);

    // Blank body preserves text and fails validation without hitting POST.
    store.updateNoteBody("   ");
    expect(await store.submitNoteDraft()).toBe(false);
    expect(store.getSnapshot().noteDraft?.body).toBe("   ");
    expect(store.getSnapshot().noteDraft?.validationError).toBeTruthy();
    expect(add).not.toHaveBeenCalled();

    // Back preserves draft; N/startCompose resumes existing draft first.
    store.updateNoteBody("Check spacing");
    store.backToList();
    expect(store.getSnapshot().mode).toBe("list");
    expect(store.getSnapshot().noteDraft?.body).toBe("Check spacing");
    expect(store.startCompose({ fromShortcut: true })).toBe(true);
    expect(store.getSnapshot().noteDraft?.elementIds).toEqual(["r1", "r2"]);
    expect(store.getSnapshot().composeFocusTick).toBe(2);

    // Missing target reconfirmation: r2 disappears -> prompts for ["r2"].
    liveIds.delete("r2");
    expect(await store.submitNoteDraft()).toBe(false);
    expect(store.getSnapshot().noteDraft?.pendingMissingIds).toEqual(["r2"]);
    expect(add).not.toHaveBeenCalled();

    // r1 also disappears before Save anyway -> must reconfirm exact new missing set ["r1", "r2"].
    liveIds.delete("r1");
    expect(await store.submitNoteDraft()).toBe(false);
    expect(store.getSnapshot().noteDraft?.pendingMissingIds).toEqual([
      "r1",
      "r2",
    ]);
    expect(add).not.toHaveBeenCalled();

    // Confirming exact missing set (all missing) submits.
    add.mockRejectedValueOnce(
      new ReviewApiError({
        kind: "invalid",
        status: 400,
        definite: true,
        message: "invalid note",
      }),
    );
    expect(await store.submitNoteDraft()).toBe(false);
    expect(add).toHaveBeenCalledTimes(1);
    // Definite rejection preserves draft text.
    expect(store.getSnapshot().noteDraft?.body).toBe("Check spacing");
    expect(store.getSnapshot().mutation).toBeNull();

    // Cancel clears only noteDraft.
    store.cancelCompose();
    expect(store.getSnapshot().noteDraft).toBeNull();
    expect(store.getSnapshot().mode).toBe("list");
  });

  it("reconciles 201 before/after SSE and add followed by immediate CLI clear", async () => {
    const d1 = deferred<Note>();
    const d2 = deferred<Note>();
    const d3 = deferred<Note>();
    const add = vi
      .fn<ReviewApi["add"]>()
      .mockReturnValueOnce(d1.promise)
      .mockReturnValueOnce(d2.promise)
      .mockReturnValueOnce(d3.promise);
    const refresh = vi.fn<ReviewApi["refresh"]>();
    const store = createReviewStore({
      api: { add, refresh },
      canvas: {
        selectedIds: () => ["r1"],
        describe: () => new Map([["r1", { type: "rectangle" }]]),
        focus: () => ({ focused: ["r1"], missing: [] }),
        setNotesOpen: vi.fn(),
        showSelectionHint: vi.fn(),
      },
    });

    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [] }));

    // Case A: 201 settles BEFORE SSE confirming frame -> updating until SSE delivers n1.
    store.startCompose();
    store.updateNoteBody("First");
    const p1 = store.submitNoteDraft();
    d1.resolve(note1);
    expect(await p1).toBe(true);
    expect(store.getSnapshot().noteDraft).toBeNull();
    expect(store.getSnapshot().notes).toEqual([]);
    expect(store.getSnapshot().mutation?.phase).toBe("updating");

    store.onNotes(JSON.stringify({ notes: [note1] }));
    expect(store.getSnapshot().mutation).toBeNull();

    // Case B: SSE confirming frame arrives BEFORE 201 settles -> guard releases on ack.
    store.startCompose();
    store.updateNoteBody("Second");
    const p2 = store.submitNoteDraft();
    store.onNotes(JSON.stringify({ notes: [note1, note2] }));
    d2.resolve(note2);
    expect(await p2).toBe(true);
    expect(store.getSnapshot().mutation).toBeNull();

    // Case C: Add followed by immediate CLI clear -> SSE delivers [] -> 201 settles -> refresh explains coalesced clear.
    const note3: Note = {
      id: "n3",
      elementIds: ["r1"],
      body: "Cleared away",
      createdAt: "2026-01-01T00:02:00Z",
    };
    store.startCompose();
    store.updateNoteBody("Cleared away");
    const p3 = store.submitNoteDraft();
    store.onNotes(JSON.stringify({ notes: [] }));
    d3.resolve(note3);
    expect(await p3).toBe(true);
    expect(store.getSnapshot().mutation?.phase).toBe("updating");

    refresh.mockResolvedValueOnce([]);
    expect(await store.refresh()).toBe(true);
    expect(store.getSnapshot().mutation).toBeNull();
    expect(store.getSnapshot().mutationNotice).toMatchObject({
      tone: "warning",
      message: expect.stringContaining("n3"),
    });
  });

  it("retains verdict and note drafts independently across modes and enforces copy guards", async () => {
    const add = vi.fn<ReviewApi["add"]>();
    const store = createReviewStore({
      api: { add },
      canvas: {
        selectedIds: () => ["r1"],
        describe: () => new Map([["r1", { type: "rectangle", label: "Box" }]]),
        focus: () => ({ focused: ["r1"], missing: [] }),
        setNotesOpen: vi.fn(),
        showSelectionHint: vi.fn(),
      },
    });

    // Cannot copy before initial snapshot.
    expect(store.prepareCopy()).toMatchObject({ ok: false });

    store.onOpen();
    store.startCompose();
    store.updateNoteBody("Draft note");
    store.startVerdict();
    store.updateVerdict("changes_requested");
    store.updateGlobalNote("Check error handling");
    store.backToList();

    // Both drafts remain retained.
    expect(store.getSnapshot().noteDraft?.body).toBe("Draft note");
    expect(store.getSnapshot().verdictDraft).toEqual({
      verdict: "changes_requested",
      globalNote: "Check error handling",
    });

    // Loading without data -> cannot copy.
    expect(store.prepareCopy()).toMatchObject({ ok: false });

    // Ready list -> copy succeeds cleanly.
    store.onNotes(JSON.stringify({ notes: [note1] }));
    const readyCopy = store.prepareCopy();
    expect(readyCopy).toMatchObject({ ok: true, stale: false });
    if (readyCopy.ok) {
      expect(readyCopy.text).toContain("Changes requested (changes_requested)");
      expect(readyCopy.text).toContain('Global note: "Check error handling"');
      expect(readyCopy.text).toContain('1. targets=["r1"] body="First note"');
    }

    // Stale requires explicit allowStale: true and injects warning.
    store.onError({ closed: false });
    expect(store.prepareCopy()).toMatchObject({ ok: false });
    const staleCopy = store.prepareCopy({ allowStale: true });
    expect(staleCopy).toMatchObject({ ok: true, stale: true });
    if (staleCopy.ok) {
      expect(staleCopy.text).toContain(
        "WARNING: Last known notes; may be out of date.",
      );
    }

    // Cancelling verdict clears ONLY verdictDraft, preserving noteDraft.
    store.cancelVerdict();
    expect(store.getSnapshot().verdictDraft).toEqual({
      verdict: null,
      globalNote: "",
    });
    expect(store.getSnapshot().noteDraft?.body).toBe("Draft note");

    // Cancelling compose clears ONLY noteDraft, preserving verdictDraft.
    store.startVerdict();
    store.updateVerdict("approved");
    store.cancelCompose();
    expect(store.getSnapshot().noteDraft).toBeNull();
    expect(store.getSnapshot().verdictDraft.verdict).toBe("approved");
  });

  it("submits exact payload without duplicate calls, clears only verdictDraft on delivered true, and ignores late teardown results", async () => {
    const d1 = deferred<{ delivered: boolean }>();
    const d2 = deferred<{ delivered: boolean }>();
    const submit = vi
      .fn<ReviewApi["submit"]>()
      .mockReturnValueOnce(d1.promise)
      .mockReturnValueOnce(d2.promise);
    const store = createReviewStore({
      api: { submit },
      canvas: {
        selectedIds: () => ["r1"],
        describe: () => new Map([["r1", { type: "rectangle", label: "Box" }]]),
        focus: () => ({ focused: ["r1"], missing: [] }),
        setNotesOpen: vi.fn(),
        showSelectionHint: vi.fn(),
      },
    });

    // Cannot submit before ready snapshot.
    store.onOpen();
    store.startVerdict();
    store.updateVerdict("approved_with_notes");
    store.updateGlobalNote("Check retry path");
    expect(await store.submitReview()).toBe(false);
    expect(submit).not.toHaveBeenCalled();

    // Unrelated noteDraft should survive verdict delivery.
    store.startCompose();
    store.updateNoteBody("Unsaved note");
    store.startVerdict();

    store.onNotes(JSON.stringify({ notes: [note1] }));
    const p1 = store.submitReview();
    expect(store.getSnapshot().verdictSubmit?.phase).toBe("sending");
    expect(store.getSnapshot().mutation).toEqual({
      phase: "pending",
      kind: "submit",
    });

    // Duplicate submit while sending is blocked.
    expect(await store.submitReview()).toBe(false);
    expect(submit).toHaveBeenCalledTimes(1);
    expect(submit).toHaveBeenCalledWith(
      { verdict: "approved_with_notes", globalNote: "Check retry path" },
      expect.any(AbortSignal),
    );

    d1.resolve({ delivered: true });
    expect(await p1).toBe(true);
    expect(store.getSnapshot().mode).toBe("list");
    expect(store.getSnapshot().verdictDraft).toEqual({
      verdict: null,
      globalNote: "",
    });
    expect(store.getSnapshot().verdictSubmit).toBeNull();
    expect(store.getSnapshot().mutation).toBeNull();
    expect(store.getSnapshot().mutationNotice).toMatchObject({
      tone: "info",
      message: expect.stringContaining("delivered"),
    });
    expect(store.getSnapshot().notes).toEqual([note1]);
    expect(store.getSnapshot().noteDraft?.body).toBe("Unsaved note");

    // Teardown while submit is in flight ignores late settlement.
    store.startVerdict();
    store.updateVerdict("approved");
    const p2 = store.submitReview();
    expect(submit).toHaveBeenCalledTimes(2);
    store.dispose();
    d2.resolve({ delivered: true });
    expect(await p2).toBe(false);
  });

  it("handles no_waiter fallback, ambiguous uncertainty, definite rejections, frozen copy after clear/disconnect, and Try again", async () => {
    const submit = vi
      .fn<ReviewApi["submit"]>()
      // 1: definite 400 rejection
      .mockRejectedValueOnce(
        new ReviewApiError({
          kind: "invalid",
          status: 400,
          definite: true,
          message: "Verdict rejected",
        }),
      )
      // 2: 503 unavailable rejection
      .mockRejectedValueOnce(
        new ReviewApiError({
          kind: "unavailable",
          status: 503,
          definite: true,
          message: "Review service unavailable",
        }),
      )
      // 3: delivered: false (no waiter)
      .mockResolvedValueOnce({ delivered: false })
      // 4: ambiguous network failure
      .mockRejectedValueOnce(
        new ReviewApiError({
          kind: "network",
          definite: false,
          message: "Failed to fetch",
        }),
      );

    const store = createReviewStore({ api: { submit } });
    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [note1, note2] }));
    store.startVerdict();
    store.updateVerdict("changes_requested");
    store.updateGlobalNote("Fix diagram");

    // 1. Definite 400 keeps editable draft + error, clears error on edit.
    expect(await store.submitReview()).toBe(false);
    expect(store.getSnapshot().verdictSubmit).toEqual({
      phase: "error",
      message: "Verdict rejected",
    });
    expect(store.getSnapshot().verdictDraft).toEqual({
      verdict: "changes_requested",
      globalNote: "Fix diagram",
    });
    store.updateGlobalNote("Fix diagram v2");
    expect(store.getSnapshot().verdictSubmit).toBeNull();

    // 2. 503 marks stale and retains editable draft.
    expect(await store.submitReview()).toBe(false);
    expect(store.getSnapshot().freshness).toBe("stale");
    expect(store.getSnapshot().verdictSubmit).toEqual({
      phase: "error",
      message: "Review service unavailable",
    });

    // Recover SSE and submit -> 200 { delivered: false }.
    store.onNotes(JSON.stringify({ notes: [note1, note2] }));
    expect(await store.submitReview()).toBe(false);
    expect(submit).toHaveBeenCalledTimes(3);
    expect(store.getSnapshot().verdictSubmit).toMatchObject({
      phase: "fallback",
      reason: "no_waiter",
      attempt: {
        verdict: "changes_requested",
        globalNote: "Fix diagram v2",
        notes: [note1, note2],
      },
    });

    // Live SSE clears notes and closes connection -> fallback copy STILL uses frozen attempt!
    store.onNotes(JSON.stringify({ notes: [] }));
    store.onError({ closed: true });
    const frozenCopy = store.prepareCopy();
    expect(frozenCopy).toMatchObject({ ok: true, stale: false });
    if (frozenCopy.ok) {
      expect(frozenCopy.text).toContain(
        "Attempt: Frozen submitted review attempt",
      );
      expect(frozenCopy.text).toContain('Global note: "Fix diagram v2"');
      expect(frozenCopy.text).toContain("Notes (2):");
      expect(frozenCopy.text).toContain('1. targets=["r1"] body="First note"');
      expect(frozenCopy.text).toContain(
        '2. targets=["r2","r3"] body="Second note"',
      );
    }

    // Reopen with notes: [] -> Try again returns to Editing with inputs intact + divergence notice.
    store.onOpen();
    store.onNotes(JSON.stringify({ notes: [] }));
    store.retryVerdict();
    expect(store.getSnapshot().verdictSubmit).toBeNull();
    expect(store.getSnapshot().verdictDraft).toEqual({
      verdict: "changes_requested",
      globalNote: "Fix diagram v2",
    });
    expect(store.getSnapshot().verdictListChangedNotice).toContain(
      "0 notes now",
    );

    // 4. Ambiguous network error enters fallback with reason "uncertain" (no automatic replay).
    expect(await store.submitReview()).toBe(false);
    expect(submit).toHaveBeenCalledTimes(4);
    expect(store.getSnapshot().verdictSubmit).toMatchObject({
      phase: "fallback",
      reason: "uncertain",
    });
  });
});
