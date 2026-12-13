import type { HTMLAttributes, ReactElement, ReactNode } from "react";
import type { ChromeTone } from "@/components/ui/tone";
import { TONE_DOT_CLASS } from "@/components/ui/tone";

interface ChromePillProps extends HTMLAttributes<HTMLDivElement> {
  readonly tone: ChromeTone;
  readonly active?: boolean;
  readonly children: ReactNode;
}

export function ChromePill({
  tone,
  active = false,
  children,
  className,
  ...rest
}: ChromePillProps): ReactElement {
  return (
    <div
      role="status"
      aria-live="polite"
      className={`flex h-[var(--lg-button-size)] select-none items-center gap-2 rounded-[var(--border-radius-lg)] bg-chrome-bg px-2.5 text-xs font-medium text-chrome-fg shadow-[var(--shadow-island)] transition-[box-shadow] duration-500${className ? ` ${className}` : ""}`}
      {...rest}
    >
      <span
        aria-hidden="true"
        className={`size-1.5 shrink-0 rounded-full ${TONE_DOT_CLASS[tone]}${active ? " animate-pulse" : ""}`}
      />
      <span>{children}</span>
    </div>
  );
}
