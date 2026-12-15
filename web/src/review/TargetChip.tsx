import type { ReactElement } from "react";
import type { TargetLabel } from "@/review/types";

export const MAX_VISIBLE_TARGET_CHIPS = 3;

function formatChipTitle(id: string, target: TargetLabel | undefined): string {
  if (!target) {
    return `Missing element (${id})`;
  }
  return target.label ? `${target.label} (${id})` : `${target.type} (${id})`;
}

export function TargetChip({
  id,
  target,
}: {
  readonly id: string;
  readonly target: TargetLabel | undefined;
}): ReactElement {
  if (!target) {
    return (
      <span
        data-testid="note-target-chip"
        data-element-id={id}
        data-missing="true"
        title={`Missing element (${id})`}
        className="inline-flex max-w-full items-center gap-1 rounded-[var(--border-radius-md)] border border-dashed border-[var(--color-border-outline-variant)]/75 bg-[var(--color-surface-low)] px-2.5 py-0.5 text-[13px] font-medium text-[var(--color-on-surface)]/75"
      >
        <span className="truncate">Missing · {id}</span>
      </span>
    );
  }
  const display = target.label ? target.label : `${target.type} · ${id}`;
  const title = formatChipTitle(id, target);
  return (
    <span
      data-testid="note-target-chip"
      data-element-id={id}
      data-missing="false"
      title={title}
      className="inline-flex max-w-full items-center rounded-[var(--border-radius-md)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--color-surface-low)] px-2.5 py-0.5 text-[13px] font-medium text-[var(--color-on-surface)]"
    >
      <span className="truncate">{display}</span>
      {target.label ? <span className="sr-only"> ({id})</span> : null}
    </span>
  );
}

export function TargetChipList({
  elementIds,
  targetLabels,
  maxVisible = MAX_VISIBLE_TARGET_CHIPS,
}: {
  readonly elementIds: readonly string[];
  readonly targetLabels: ReadonlyMap<string, TargetLabel>;
  readonly maxVisible?: number;
}): ReactElement {
  const visible = elementIds.slice(0, maxVisible);
  const overflow = elementIds.slice(maxVisible);
  const overflowTitle = overflow
    .map((id) => formatChipTitle(id, targetLabels.get(id)))
    .join(", ");

  return (
    <>
      {visible.map((id) => (
        <TargetChip key={id} id={id} target={targetLabels.get(id)} />
      ))}
      {overflow.length > 0 ? (
        <span
          data-testid="note-target-more"
          title={overflowTitle}
          className="inline-flex max-w-full items-center rounded-[var(--border-radius-md)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--color-surface-low)] px-2.5 py-0.5 text-[13px] font-medium text-[var(--color-on-surface)]/75"
        >
          <span>and {overflow.length} more</span>
          <span className="sr-only"> ({overflow.join(", ")})</span>
        </span>
      ) : null}
    </>
  );
}
