import { describe, expect, it, vi } from "vitest";
import {
  createEventSourceFactory,
  type FakeEventSource,
} from "@/test/fakeEventSource";
import {
  createEventStream,
  type EventStreamHandlers,
  type NotesReceiver,
  type RenderNotificationHandler,
} from "./stream";

function handlersSpy() {
  return {
    onOpen: vi.fn<EventStreamHandlers["onOpen"]>(),
    onEvent: vi.fn<EventStreamHandlers["onEvent"]>(),
    onError: vi.fn<EventStreamHandlers["onError"]>(),
  };
}

function receiverSpy() {
  return {
    onOpen: vi.fn<NotesReceiver["onOpen"]>(),
    onNotes: vi.fn<NotesReceiver["onNotes"]>(),
    onError: vi.fn<NotesReceiver["onError"]>(),
  };
}

function setup(receiver?: NotesReceiver) {
  const { sources, factory } = createEventSourceFactory();
  const onRender = vi.fn<RenderNotificationHandler>();
  const stream = createEventStream(onRender, factory, receiver);
  return { sources, stream, onRender };
}

function liveSources(sources: readonly FakeEventSource[]): FakeEventSource[] {
  return sources.filter((source) => source.readyState !== 2);
}

describe("createEventStream connection", () => {
  it("stays idle until the first subscriber", () => {
    const { sources, stream } = setup();
    expect(sources).toHaveLength(0);
    stream.stop();
    expect(sources).toHaveLength(0);
  });

  it("opens one /api/events source with every listener installed synchronously", () => {
    const { sources, stream } = setup();
    stream.subscribe(handlersSpy());

    expect(sources).toHaveLength(1);
    expect(sources[0].url).toBe("/api/events");
    for (const type of [
      "open",
      "error",
      "scene",
      "invalid",
      "render",
      "notes",
    ]) {
      expect(sources[0].listenerCount(type), type).toBe(1);
    }
  });

  it("shares one source among subscribers and fans events out", () => {
    const { sources, stream } = setup();
    const first = handlersSpy();
    const second = handlersSpy();
    stream.subscribe(first);
    stream.subscribe(second);
    expect(sources).toHaveLength(1);

    sources[0].emitOpen();
    sources[0].emitScene({ status: "ok", revision: 2 });
    sources[0].emitInvalid({ status: "invalid", revision: 3 });
    sources[0].emitError(false);

    for (const handlers of [first, second]) {
      expect(handlers.onOpen).toHaveBeenCalledTimes(1);
      expect(handlers.onEvent).toHaveBeenNthCalledWith(
        1,
        "scene",
        JSON.stringify({ status: "ok", revision: 2 }),
      );
      expect(handlers.onEvent).toHaveBeenNthCalledWith(
        2,
        "invalid",
        JSON.stringify({ status: "invalid", revision: 3 }),
      );
      expect(handlers.onError).toHaveBeenCalledWith({ closed: false });
    }
  });

  it("closing a subscription only unsubscribes and keeps the source for repeat loads", () => {
    const { sources, stream } = setup();
    const first = handlersSpy();
    const subscription = stream.subscribe(first);
    subscription.close();
    subscription.close();

    expect(sources[0].readyState).not.toBe(2);
    expect(sources[0].listenerCount("scene")).toBe(1);
    sources[0].emitScene({ status: "ok" });
    expect(first.onEvent).not.toHaveBeenCalled();

    const second = handlersSpy();
    stream.subscribe(second);
    expect(sources).toHaveLength(1);
    sources[0].emitScene({ status: "ok" });
    expect(second.onEvent).toHaveBeenCalledTimes(1);
  });

  it("replays an open connection to a late subscriber exactly once", async () => {
    const { sources, stream } = setup();
    stream.subscribe(handlersSpy());
    sources[0].emitOpen();

    const late = handlersSpy();
    stream.subscribe(late);
    expect(late.onOpen).not.toHaveBeenCalled();
    await Promise.resolve();
    expect(late.onOpen).toHaveBeenCalledTimes(1);
  });

  it("does not replay when the live event already reached the subscriber", async () => {
    const { sources, stream } = setup();
    stream.subscribe(handlersSpy());
    sources[0].emitOpen();

    const late = handlersSpy();
    stream.subscribe(late);
    sources[0].emitOpen();
    await Promise.resolve();
    expect(late.onOpen).toHaveBeenCalledTimes(1);
  });

  it("does not replay to a subscriber that closed before the microtask", async () => {
    const { sources, stream } = setup();
    stream.subscribe(handlersSpy());
    sources[0].emitOpen();

    const late = handlersSpy();
    stream.subscribe(late).close();
    await Promise.resolve();
    expect(late.onOpen).not.toHaveBeenCalled();
  });

  it("replays a reconnecting state and never a not-yet-open one", async () => {
    const { sources, stream } = setup();
    stream.subscribe(handlersSpy());
    const connecting = handlersSpy();
    stream.subscribe(connecting);
    await Promise.resolve();
    expect(connecting.onOpen).not.toHaveBeenCalled();
    expect(connecting.onError).not.toHaveBeenCalled();

    sources[0].emitOpen();
    sources[0].emitError(false);
    const late = handlersSpy();
    stream.subscribe(late);
    await Promise.resolve();
    expect(late.onError).toHaveBeenCalledWith({ closed: false });
    expect(late.onOpen).not.toHaveBeenCalled();
  });

  it("keeps the native source across reconnects and reports the next open", () => {
    const { sources, stream } = setup();
    const handlers = handlersSpy();
    stream.subscribe(handlers);
    sources[0].emitOpen();
    sources[0].emitError(false);
    sources[0].emitOpen();

    expect(sources).toHaveLength(1);
    expect(handlers.onOpen).toHaveBeenCalledTimes(2);
  });

  it("drops a permanently closed source and opens a fresh one for the next subscriber", () => {
    const { sources, stream } = setup();
    const first = handlersSpy();
    const firstSubscription = stream.subscribe(first);
    sources[0].emitError(true);
    firstSubscription.close();

    expect(first.onError).toHaveBeenCalledWith({ closed: true });
    expect(sources[0].readyState).toBe(2);
    expect(sources[0].listenerCount("render")).toBe(0);

    const next = handlersSpy();
    stream.subscribe(next);
    expect(sources).toHaveLength(2);
    sources[1].emitOpen();
    expect(next.onOpen).toHaveBeenCalledTimes(1);
    expect(first.onOpen).not.toHaveBeenCalled();
  });
});

describe("createEventStream render notifications", () => {
  it("delivers valid notifications with an abort signal, even with no subscribers", () => {
    const { sources, stream, onRender } = setup();
    stream.subscribe(handlersSpy()).close();

    sources[0].emitRender({ requestId: "req-1" });

    expect(onRender).toHaveBeenCalledTimes(1);
    expect(onRender.mock.calls[0][0]).toBe("req-1");
    expect(onRender.mock.calls[0][1].aborted).toBe(false);
  });

  it.each([
    ["not json", () => "not json"],
    ["missing id", () => JSON.stringify({})],
    ["numeric id", () => JSON.stringify({ requestId: 7 })],
    ["empty id", () => JSON.stringify({ requestId: "" })],
    ["null body", () => "null"],
    ["array body", () => "[]"],
  ])("ignores a malformed notification: %s", (_name, data) => {
    const { sources, stream, onRender } = setup();
    stream.subscribe(handlersSpy());
    sources[0].emitRawRender(data());
    expect(onRender).not.toHaveBeenCalled();
  });

  it("does not forward render events to sync subscribers", () => {
    const { sources, stream } = setup();
    const handlers = handlersSpy();
    stream.subscribe(handlers);
    sources[0].emitRender({ requestId: "req-1" });
    expect(handlers.onEvent).not.toHaveBeenCalled();
  });
});

describe("createEventStream stop", () => {
  it("removes listeners, closes the source, aborts render work and ignores stale callbacks", () => {
    const { sources, stream, onRender } = setup();
    const handlers = handlersSpy();
    stream.subscribe(handlers);
    sources[0].emitRender({ requestId: "req-1" });
    const signal = onRender.mock.calls[0][1];

    stream.stop();

    expect(signal.aborted).toBe(true);
    expect(sources[0].readyState).toBe(2);
    for (const type of [
      "open",
      "error",
      "scene",
      "invalid",
      "render",
      "notes",
    ]) {
      expect(sources[0].listenerCount(type), type).toBe(0);
    }
    sources[0].emitOpen();
    sources[0].emitScene({ status: "ok" });
    sources[0].emitRender({ requestId: "req-2" });
    expect(handlers.onOpen).not.toHaveBeenCalled();
    expect(handlers.onEvent).not.toHaveBeenCalled();
    expect(onRender).toHaveBeenCalledTimes(1);
    expect(() => stream.stop()).not.toThrow();
  });

  it("restarts on the next subscribe with a fresh signal (StrictMode)", () => {
    const { sources, stream, onRender } = setup();
    stream.subscribe(handlersSpy());
    stream.stop();

    const handlers = handlersSpy();
    stream.subscribe(handlers);
    expect(sources).toHaveLength(2);
    expect(liveSources(sources)).toEqual([sources[1]]);

    sources[1].emitOpen();
    sources[1].emitRender({ requestId: "req-2" });
    expect(handlers.onOpen).toHaveBeenCalledTimes(1);
    expect(onRender.mock.calls[0][1].aborted).toBe(false);
  });

  it("drops subscribers registered before the stop", () => {
    const { sources, stream } = setup();
    const stale = handlersSpy();
    stream.subscribe(stale);
    stream.stop();
    stream.subscribe(handlersSpy());
    sources[1].emitOpen();
    expect(stale.onOpen).not.toHaveBeenCalled();
  });
});

describe("createEventStream notes receiver", () => {
  it("operates cleanly without a receiver when notes frames arrive", () => {
    const { sources, stream, onRender } = setup();
    const handlers = handlersSpy();
    stream.subscribe(handlers);

    sources[0].emitOpen();
    sources[0].emitNotes({ notes: [{ id: "n1" }] });
    sources[0].emitRawNotes("not-json");
    sources[0].emitError(false);

    expect(handlers.onOpen).toHaveBeenCalledTimes(1);
    expect(handlers.onEvent).not.toHaveBeenCalled();
    expect(handlers.onError).toHaveBeenCalledWith({ closed: false });
    expect(onRender).not.toHaveBeenCalled();
  });

  it("captures an immediate first notes frame synchronously and keeps raw payloads", () => {
    const receiver = receiverSpy();
    const { sources, stream, onRender } = setup(receiver);
    const handlers = handlersSpy();
    stream.subscribe(handlers);

    expect(sources[0].listenerCount("notes")).toBe(1);
    const firstFrame = JSON.stringify({ notes: [{ id: "n1", body: "hi" }] });
    sources[0].emitRawNotes(firstFrame);
    sources[0].emitRawNotes(123);

    expect(receiver.onNotes).toHaveBeenNthCalledWith(1, firstFrame);
    expect(receiver.onNotes).toHaveBeenNthCalledWith(2, 123);
    expect(handlers.onEvent).not.toHaveBeenCalled();
    expect(onRender).not.toHaveBeenCalled();
  });

  it("isolates notes frames from scene/invalid/render events and late-subscriber replays", async () => {
    const receiver = receiverSpy();
    const { sources, stream, onRender } = setup(receiver);
    const first = handlersSpy();
    stream.subscribe(first);

    sources[0].emitOpen();
    expect(receiver.onOpen).toHaveBeenCalledTimes(1);

    const late = handlersSpy();
    stream.subscribe(late);
    await Promise.resolve();
    expect(late.onOpen).toHaveBeenCalledTimes(1);
    expect(receiver.onOpen).toHaveBeenCalledTimes(1);

    sources[0].emitScene({ status: "ok", revision: 2 });
    sources[0].emitInvalid({ status: "invalid", revision: 3 });
    sources[0].emitRender({ requestId: "req-1" });
    expect(receiver.onNotes).not.toHaveBeenCalled();
    expect(onRender).toHaveBeenCalledTimes(1);

    sources[0].emitError(false);
    expect(receiver.onError).toHaveBeenCalledTimes(1);
    expect(receiver.onError).toHaveBeenLastCalledWith({ closed: false });

    const lateWhileReconnecting = handlersSpy();
    stream.subscribe(lateWhileReconnecting);
    await Promise.resolve();
    expect(lateWhileReconnecting.onError).toHaveBeenCalledWith({
      closed: false,
    });
    expect(receiver.onError).toHaveBeenCalledTimes(1);
  });

  it("contains receiver errors without disrupting scene subscribers or render notifications", () => {
    const receiver = receiverSpy();
    receiver.onOpen.mockImplementation(() => {
      throw new Error("open boom");
    });
    receiver.onNotes.mockImplementation(() => {
      throw new Error("decode boom");
    });
    receiver.onError.mockImplementation(() => {
      throw new Error("error boom");
    });
    const { sources, stream, onRender } = setup(receiver);
    const handlers = handlersSpy();
    stream.subscribe(handlers);

    expect(() => {
      sources[0].emitOpen();
      sources[0].emitRawNotes("{bad");
      sources[0].emitScene({ status: "ok", revision: 2 });
      sources[0].emitRender({ requestId: "req-1" });
      sources[0].emitError(false);
    }).not.toThrow();

    expect(handlers.onOpen).toHaveBeenCalledTimes(1);
    expect(handlers.onEvent).toHaveBeenCalledTimes(1);
    expect(handlers.onError).toHaveBeenCalledTimes(1);
    expect(onRender).toHaveBeenCalledTimes(1);
  });

  it("forwards reconnects, terminal closure, and ignores stale sources after close or stop/reuse", () => {
    const receiver = receiverSpy();
    const { sources, stream } = setup(receiver);
    stream.subscribe(handlersSpy());

    sources[0].emitOpen();
    sources[0].emitError(false);
    sources[0].emitOpen();
    expect(receiver.onOpen).toHaveBeenCalledTimes(2);
    expect(receiver.onError).toHaveBeenNthCalledWith(1, { closed: false });

    sources[0].emitError(true);
    expect(receiver.onError).toHaveBeenNthCalledWith(2, { closed: true });
    expect(sources[0].readyState).toBe(2);
    expect(sources[0].listenerCount("notes")).toBe(0);

    sources[0].emitOpen();
    sources[0].emitNotes({ notes: [] });
    sources[0].emitError(false);
    expect(receiver.onOpen).toHaveBeenCalledTimes(2);
    expect(receiver.onNotes).not.toHaveBeenCalled();
    expect(receiver.onError).toHaveBeenCalledTimes(2);

    stream.subscribe(handlersSpy());
    expect(sources).toHaveLength(2);
    sources[1].emitOpen();
    sources[1].emitNotes({ notes: [{ id: "n2" }] });
    expect(receiver.onOpen).toHaveBeenCalledTimes(3);
    expect(receiver.onNotes).toHaveBeenCalledTimes(1);

    stream.stop();
    expect(sources[1].listenerCount("notes")).toBe(0);
    sources[1].emitOpen();
    sources[1].emitNotes({ notes: [] });
    sources[1].emitError(true);
    expect(receiver.onOpen).toHaveBeenCalledTimes(3);
    expect(receiver.onNotes).toHaveBeenCalledTimes(1);
    expect(receiver.onError).toHaveBeenCalledTimes(2);

    stream.subscribe(handlersSpy());
    expect(sources).toHaveLength(3);
    sources[2].emitOpen();
    sources[2].emitNotes({ notes: [] });
    expect(receiver.onOpen).toHaveBeenCalledTimes(4);
    expect(receiver.onNotes).toHaveBeenCalledTimes(2);
  });
});
