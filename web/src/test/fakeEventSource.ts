import type { EventSourceLike } from "@/events/stream";

const EVENT_SOURCE_OPEN = 1;
const EVENT_SOURCE_CLOSED = 2;

export class FakeEventSource implements EventSourceLike {
  static readonly instances: FakeEventSource[] = [];

  static reset(): void {
    FakeEventSource.instances.length = 0;
  }

  readonly url: string;
  readyState = 0;
  private readonly listeners = new Map<string, Set<(event: Event) => void>>();

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: (event: Event) => void): void {
    const listeners =
      this.listeners.get(type) ?? new Set<(event: Event) => void>();
    listeners.add(listener);
    this.listeners.set(type, listeners);
  }

  removeEventListener(type: string, listener: (event: Event) => void): void {
    this.listeners.get(type)?.delete(listener);
  }

  close(): void {
    this.readyState = EVENT_SOURCE_CLOSED;
  }

  listenerCount(type: string): number {
    return this.listeners.get(type)?.size ?? 0;
  }

  emitOpen(): void {
    this.readyState = EVENT_SOURCE_OPEN;
    this.dispatch("open", new Event("open"));
  }

  emitScene(state: unknown): void {
    this.emitState("scene", state);
  }

  emitInvalid(state: unknown): void {
    this.emitState("invalid", state);
  }

  emitRender(payload: unknown): void {
    this.emitRawRender(JSON.stringify(payload));
  }

  emitRawRender(data: string): void {
    this.dispatch("render", new MessageEvent("render", { data }));
  }

  emitRawScene(data: string): void {
    this.dispatch("scene", new MessageEvent("scene", { data }));
  }

  emitNotes(payload: unknown): void {
    this.emitRawNotes(JSON.stringify(payload));
  }

  emitRawNotes(data: unknown): void {
    this.dispatch("notes", new MessageEvent("notes", { data }));
  }

  emitError(closed: boolean): void {
    this.readyState = closed ? EVENT_SOURCE_CLOSED : 0;
    this.dispatch("error", new Event("error"));
  }

  private emitState(type: "scene" | "invalid", state: unknown): void {
    this.dispatch(
      type,
      new MessageEvent(type, { data: JSON.stringify(state) }),
    );
  }

  private dispatch(type: string, event: Event): void {
    for (const listener of [...(this.listeners.get(type) ?? [])]) {
      listener(event);
    }
  }
}

export function createEventSourceFactory(): {
  readonly sources: FakeEventSource[];
  readonly factory: (url: string) => FakeEventSource;
} {
  const sources: FakeEventSource[] = [];
  return {
    sources,
    factory: (url) => {
      const source = new FakeEventSource(url);
      sources.push(source);
      return source;
    },
  };
}
