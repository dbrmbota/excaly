import type { ReactElement } from "react";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { TONE_DOT_CLASS } from "@/components/ui/tone";
import type { SyncSnapshotStore } from "@/sync/controller";

export interface InvalidDiskBannerProps {
  readonly store: SyncSnapshotStore;
  readonly onOverwrite: () => void;
}

export function InvalidDiskBanner({
  store,
  onOverwrite,
}: InvalidDiskBannerProps): ReactElement | null {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const detailsId = useId();
  const [confirmingRevision, setConfirmingRevision] = useState<number | null>(
    null,
  );
  const [detailsOpen, setDetailsOpen] = useState(false);
  const errorRef = useRef<HTMLParagraphElement | null>(null);
  const [isTruncated, setIsTruncated] = useState(false);
  const visible =
    snapshot.phase === "invalid" && snapshot.saveStatus !== "saving";
  const confirming =
    visible &&
    confirmingRevision !== null &&
    confirmingRevision === snapshot.revision;

  useEffect(() => {
    if (!visible) {
      setDetailsOpen(false);
      setConfirmingRevision(null);
    }
  }, [visible]);

  useLayoutEffect(() => {
    const error = errorRef.current;
    if (!visible || detailsOpen || error === null) {
      return;
    }
    const measure = () => {
      setIsTruncated(error.scrollWidth > error.clientWidth);
    };
    measure();
    const observer =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(measure);
    observer?.observe(error);
    const mutationObserver = new MutationObserver(measure);
    mutationObserver.observe(error, {
      childList: true,
      characterData: true,
      subtree: true,
    });
    return () => {
      observer?.disconnect();
      mutationObserver.disconnect();
    };
  }, [visible, detailsOpen]);

  useEffect(() => {
    if (!confirming) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setConfirmingRevision(null);
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [confirming]);

  if (!visible) {
    return null;
  }

  const showOverwriteError =
    snapshot.saveStatus === "error" && snapshot.lastError;
  const buttonClass =
    "inline-flex h-7 cursor-pointer items-center justify-center rounded-[var(--border-radius-md)] px-2.5 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-1";
  const plainButtonClass =
    buttonClass +
    " border border-transparent text-chrome-fg hover:bg-[var(--button-hover-bg)]";

  return (
    <div className="pointer-events-none absolute inset-x-0 bottom-[var(--editor-container-padding,1rem)] z-[var(--zIndex-toast,50)] flex justify-center px-4">
      <div
        role="alert"
        data-testid="invalid-disk-banner"
        data-revision={String(snapshot.revision ?? "")}
        data-confirming={String(confirming)}
        className="pointer-events-auto flex w-full max-w-xl flex-col gap-2 rounded-[var(--border-radius-lg)] bg-chrome-bg p-3 text-chrome-fg shadow-[var(--shadow-island)] transition-[box-shadow] duration-500 animate-[excaly-notice-in_180ms_cubic-bezier(0.16,1,0.3,1)_both] motion-reduce:animate-none"
      >
        <div className="flex items-start gap-2">
          <span
            aria-hidden="true"
            className={`mt-1.5 size-2 shrink-0 rounded-full ${TONE_DOT_CLASS.warning}`}
          />
          <div className="min-w-0 flex-1">
            <p className="text-[13px] font-semibold">
              Sync paused — invalid file on disk
            </p>
            <p
              ref={errorRef}
              id={detailsId}
              data-testid="invalid-disk-error-details"
              className={
                detailsOpen
                  ? "max-h-32 overflow-auto font-mono text-xs whitespace-pre-wrap break-all text-chrome-fg/70"
                  : "truncate font-mono text-xs text-chrome-fg/70"
              }
              title={snapshot.diskError ?? undefined}
            >
              {snapshot.diskError}
            </p>
          </div>
        </div>

        {showOverwriteError ? (
          <p
            data-testid="invalid-disk-overwrite-error"
            className="text-xs font-medium text-tone-danger"
          >
            Overwrite failed: {snapshot.lastError}
          </p>
        ) : null}

        <div className="flex items-center gap-2">
          {detailsOpen || isTruncated ? (
            <button
              type="button"
              data-testid="invalid-disk-details-toggle"
              aria-expanded={detailsOpen}
              aria-controls={detailsId}
              onClick={() => setDetailsOpen((open) => !open)}
              className="cursor-pointer text-xs font-medium text-chrome-fg/70 transition-colors hover:text-chrome-fg focus-visible:outline-2 focus-visible:outline-offset-1"
            >
              {detailsOpen ? "Hide details" : "Details"}
            </button>
          ) : null}
          <span className="ml-auto" />
          {confirming ? (
            <>
              <button
                type="button"
                data-testid="invalid-disk-cancel"
                onClick={() => setConfirmingRevision(null)}
                className={plainButtonClass}
              >
                Cancel
              </button>
              <button
                type="button"
                data-testid="invalid-disk-confirm"
                onClick={() => {
                  setConfirmingRevision(null);
                  onOverwrite();
                }}
                className={
                  buttonClass +
                  " border border-tone-danger/40 bg-tone-danger/10 text-tone-danger hover:bg-tone-danger/20"
                }
              >
                Confirm overwrite
              </button>
            </>
          ) : (
            <button
              type="button"
              data-testid="invalid-disk-overwrite"
              onClick={() => setConfirmingRevision(snapshot.revision)}
              className={plainButtonClass}
            >
              Overwrite disk
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
