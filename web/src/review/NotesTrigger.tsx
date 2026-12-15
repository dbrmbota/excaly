import type { UIAppState } from "@excalidraw/excalidraw/types";
import type { ReactElement } from "react";
import { useSyncExternalStore } from "react";
import { NOTES_SIDEBAR_NAME } from "@/review/canvas";
import type { ReviewStore } from "@/review/store";

interface NotesTriggerProps {
  readonly store: ReviewStore;
  readonly appState: Pick<UIAppState, "openSidebar">;
  readonly isMobile?: boolean;
  readonly onToggle: () => void;
}

export function NotesTrigger({
  store,
  appState,
  isMobile = false,
  onToggle,
}: NotesTriggerProps): ReactElement {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const open = appState.openSidebar?.name === NOTES_SIDEBAR_NAME;
  const count = snapshot.notes === null ? null : snapshot.notes.length;
  const label = count === null ? "Notes" : `Notes (${count})`;
  const titleHint = `${label} — press N on canvas to add a note`;

  const button = (
    <button
      type="button"
      onClick={onToggle}
      title={titleHint}
      aria-label={label}
      aria-description="Press N on the canvas with elements selected to add a note"
      aria-expanded={open}
      data-testid="notes-trigger"
      data-open={String(open)}
      data-mobile={String(isMobile)}
      className={`sidebar-trigger shrink-0 whitespace-nowrap leading-none select-none${
        open ? " active" : ""
      }${
        isMobile
          ? " !w-[calc(var(--lg-icon-size)+1.25rem)] !justify-center !px-0 !shadow-none"
          : ""
      }`}
    >
      <svg
        aria-hidden="true"
        viewBox="0 0 20 20"
        fill="none"
        className="size-[var(--lg-icon-size)] shrink-0"
      >
        <path
          d="M3.5 5.5A2.5 2.5 0 0 1 6 3h8a2.5 2.5 0 0 1 2.5 2.5v6A2.5 2.5 0 0 1 14 14H8.25L4.5 17v-3.2A2.5 2.5 0 0 1 3.5 11.5v-6Z"
          stroke="currentColor"
          strokeWidth="1.5"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
      {isMobile ? null : <span className="whitespace-nowrap">{label}</span>}
    </button>
  );

  if (!isMobile) {
    return button;
  }

  return (
    <div className="absolute top-[calc(5rem-var(--editor-container-padding))] right-[calc(var(--editor-container-padding)*-1)] z-[1] overflow-hidden rounded-tl-[var(--border-radius-lg)] border border-r-0 border-b-0 border-[var(--sidebar-border-color)] bg-[var(--island-bg-color)]">
      {button}
    </div>
  );
}
