import type { ReactElement } from "react";
import { useEffect, useState, useSyncExternalStore } from "react";
import { TONE_DOT_CLASS } from "@/components/ui/tone";
import type { ConflictNoticeState, SyncSnapshotStore } from "@/sync/controller";

export const CONFLICT_NOTICE_EXIT_MS = 150;

interface ConflictNoticeProps {
  readonly store: SyncSnapshotStore;
  readonly onDismiss: () => void;
}

export function ConflictNotice({
  store,
  onDismiss,
}: ConflictNoticeProps): ReactElement | null {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const notice = snapshot.conflictNotice;
  const [rendered, setRendered] = useState<ConflictNoticeState | null>(notice);
  const [closing, setClosing] = useState(false);

  if (notice !== null && (rendered?.id !== notice.id || closing)) {
    setRendered(notice);
    setClosing(false);
  } else if (notice === null && rendered !== null && !closing) {
    setClosing(true);
  }

  useEffect(() => {
    if (!closing) {
      return;
    }
    const timer = setTimeout(() => {
      setRendered(null);
      setClosing(false);
    }, CONFLICT_NOTICE_EXIT_MS);
    return () => clearTimeout(timer);
  }, [closing]);

  if (rendered === null) {
    return null;
  }

  return (
    <div className="pointer-events-none absolute inset-x-0 bottom-[var(--editor-container-padding,1rem)] z-[var(--zIndex-toast,50)] flex justify-center px-4">
      <div
        role="status"
        aria-live="polite"
        aria-atomic="true"
        data-testid="conflict-notice"
        data-revision={String(rendered.revision)}
        data-state={closing ? "closing" : "open"}
        className={`flex h-[var(--lg-button-size)] select-none items-center gap-2.5 rounded-[var(--border-radius-lg)] bg-chrome-bg pr-1.5 pl-3 text-[13px] font-medium text-chrome-fg shadow-[var(--shadow-island)] motion-reduce:animate-none ${
          closing
            ? "pointer-events-none animate-[excaly-notice-out_150ms_ease-in_forwards]"
            : "pointer-events-auto animate-[excaly-notice-in_180ms_cubic-bezier(0.16,1,0.3,1)_both]"
        }`}
      >
        <span
          aria-hidden="true"
          className={`size-2 shrink-0 rounded-full ${TONE_DOT_CLASS.warning}`}
        />
        <span>File reloaded from disk</span>
        <button
          type="button"
          onClick={onDismiss}
          aria-label="Dismiss notice"
          data-testid="conflict-notice-dismiss"
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-[var(--border-radius-md)] text-chrome-fg/60 transition-colors hover:bg-[var(--button-hover-bg)] hover:text-chrome-fg focus-visible:outline-2 focus-visible:outline-offset-1"
        >
          <svg
            aria-hidden="true"
            viewBox="0 0 16 16"
            fill="none"
            className="size-3.5"
          >
            <path
              d="M4 4l8 8M12 4l-8 8"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
            />
          </svg>
        </button>
      </div>
    </div>
  );
}
