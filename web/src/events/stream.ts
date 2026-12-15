export interface EventSourceLike {
  readonly readyState: number;
  addEventListener(type: string, listener: (event: Event) => void): void;
  removeEventListener(type: string, listener: (event: Event) => void): void;
  close(): void;
}

export type EventSourceFactory = (url: string) => EventSourceLike;

export type RenderNotificationHandler = (
  requestId: string,
  signal: AbortSignal,
) => void;

export interface NotesReceiver {
  onOpen(): void;
  onNotes(data: unknown): void;
  onError(event: { readonly closed: boolean }): void;
}

export interface EventStreamHandlers {
  readonly onOpen: () => void;
  readonly onEvent: (type: "scene" | "invalid", data: unknown) => void;
  readonly onError: (event: { readonly closed: boolean }) => void;
}

export interface EventStreamSubscription {
  close(): void;
}

export interface EventStream {
  subscribe(handlers: EventStreamHandlers): EventStreamSubscription;
  stop(): void;
}

const EVENTS_PATH = "/api/events";
// Matches the WHATWG EventSource.CLOSED constant even when the global is absent.
const EVENT_SOURCE_CLOSED = 2;

type ConnectionState = "connecting" | "open" | "reconnecting";

interface Connection {
  readonly source: EventSourceLike;
  detach: () => void;
  state: ConnectionState;
}

interface Subscriber {
  readonly handlers: EventStreamHandlers;
  active: boolean;
  informed: boolean;
}

export function createEventStream(
  onRender: RenderNotificationHandler,
  factory: EventSourceFactory = (url) => new EventSource(url),
  receiver?: NotesReceiver,
): EventStream {
  const subscribers = new Set<Subscriber>();
  let connection: Connection | null = null;
  let abort = new AbortController();

  function broadcast(notify: (handlers: EventStreamHandlers) => void): void {
    for (const subscriber of [...subscribers]) {
      if (subscriber.active) {
        subscriber.informed = true;
        notify(subscriber.handlers);
      }
    }
  }

  function notifyReceiver(notify: (target: NotesReceiver) => void): void {
    if (!receiver) {
      return;
    }
    try {
      notify(receiver);
    } catch {
      // Isolate notes decoder/handler failures from the shared SSE connection.
    }
  }

  function discard(): void {
    connection?.detach();
    connection?.source.close();
    connection = null;
  }

  function connect(): Connection {
    const source = factory(EVENTS_PATH);
    const current: Connection = {
      source,
      detach: () => {},
      state: "connecting",
    };
    connection = current;
    const isCurrent = () => connection === current;

    const handleOpen = () => {
      if (!isCurrent()) {
        return;
      }
      current.state = "open";
      broadcast((handlers) => handlers.onOpen());
      notifyReceiver((target) => target.onOpen());
    };
    const handleMessage = (type: "scene" | "invalid") => (event: Event) => {
      if (isCurrent()) {
        const data = (event as MessageEvent).data;
        broadcast((handlers) => handlers.onEvent(type, data));
      }
    };
    const handleScene = handleMessage("scene");
    const handleInvalid = handleMessage("invalid");
    const handleNotes = (event: Event) => {
      if (!isCurrent()) {
        return;
      }
      const data = (event as MessageEvent).data;
      notifyReceiver((target) => target.onNotes(data));
    };
    const handleError = () => {
      if (!isCurrent()) {
        return;
      }
      const closed = source.readyState === EVENT_SOURCE_CLOSED;
      current.state = "reconnecting";
      if (closed) {
        discard();
      }
      broadcast((handlers) => handlers.onError({ closed }));
      notifyReceiver((target) => target.onError({ closed }));
    };
    const handleRender = (event: Event) => {
      if (!isCurrent()) {
        return;
      }
      const requestId = parseRequestId((event as MessageEvent).data);
      if (requestId !== null) {
        onRender(requestId, abort.signal);
      }
    };

    source.addEventListener("open", handleOpen);
    source.addEventListener("scene", handleScene);
    source.addEventListener("invalid", handleInvalid);
    source.addEventListener("notes", handleNotes);
    source.addEventListener("error", handleError);
    source.addEventListener("render", handleRender);
    current.detach = () => {
      source.removeEventListener("open", handleOpen);
      source.removeEventListener("scene", handleScene);
      source.removeEventListener("invalid", handleInvalid);
      source.removeEventListener("notes", handleNotes);
      source.removeEventListener("error", handleError);
      source.removeEventListener("render", handleRender);
    };
    return current;
  }

  return {
    subscribe(handlers) {
      const subscriber: Subscriber = {
        handlers,
        active: true,
        informed: false,
      };
      subscribers.add(subscriber);
      const attached = connection ?? connect();
      if (attached.state !== "connecting") {
        // A late subscriber missed the live event, so replay the current state once.
        queueMicrotask(() => {
          if (
            !subscriber.active ||
            subscriber.informed ||
            connection !== attached
          ) {
            return;
          }
          subscriber.informed = true;
          if (attached.state === "open") {
            handlers.onOpen();
          } else {
            handlers.onError({ closed: false });
          }
        });
      }
      return {
        close() {
          subscriber.active = false;
          subscribers.delete(subscriber);
        },
      };
    },
    stop() {
      discard();
      subscribers.clear();
      abort.abort();
      abort = new AbortController();
    },
  };
}

function parseRequestId(data: unknown): string | null {
  if (typeof data !== "string") {
    return null;
  }
  try {
    const body = JSON.parse(data) as { requestId?: unknown } | null;
    return typeof body?.requestId === "string" && body.requestId !== ""
      ? body.requestId
      : null;
  } catch {
    return null;
  }
}
