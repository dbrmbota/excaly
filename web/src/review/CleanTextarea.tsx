import type {
  ReactElement,
  PointerEvent as ReactPointerEvent,
  Ref,
  TextareaHTMLAttributes,
} from "react";
import { useEffect, useRef, useState } from "react";

interface CleanTextareaProps
  extends Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "style"> {
  readonly ref?: Ref<HTMLTextAreaElement>;
}

const MIN_TEXTAREA_HEIGHT_PX = 64;

function assignRef(
  ref: Ref<HTMLTextAreaElement> | undefined,
  node: HTMLTextAreaElement | null,
): void {
  if (typeof ref === "function") {
    ref(node);
  } else if (ref && typeof ref === "object") {
    (ref as { current: HTMLTextAreaElement | null }).current = node;
  }
}

export function CleanTextarea({
  ref,
  className = "",
  ...rest
}: CleanTextareaProps): ReactElement {
  const innerRef = useRef<HTMLTextAreaElement | null>(null);
  const [heightPx, setHeightPx] = useState<number | null>(null);
  const dragCleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    return () => {
      dragCleanupRef.current?.();
      dragCleanupRef.current = null;
    };
  }, []);

  const handlePointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    const textarea = innerRef.current;
    if (!textarea || event.button !== 0) {
      return;
    }
    event.preventDefault();
    dragCleanupRef.current?.();

    const startY = event.clientY;
    const rectHeight = textarea.getBoundingClientRect().height;
    const baseHeight =
      rectHeight > 0
        ? rectHeight
        : Math.max(MIN_TEXTAREA_HEIGHT_PX, textarea.rows * 24);

    const onPointerMove = (moveEvent: PointerEvent) => {
      const nextHeight = Math.max(
        MIN_TEXTAREA_HEIGHT_PX,
        Math.round(baseHeight + (moveEvent.clientY - startY)),
      );
      setHeightPx(nextHeight);
    };

    const cleanup = () => {
      window.removeEventListener("pointermove", onPointerMove);
      window.removeEventListener("pointerup", cleanup);
      window.removeEventListener("pointercancel", cleanup);
      if (dragCleanupRef.current === cleanup) {
        dragCleanupRef.current = null;
      }
    };

    dragCleanupRef.current = cleanup;
    window.addEventListener("pointermove", onPointerMove);
    window.addEventListener("pointerup", cleanup);
    window.addEventListener("pointercancel", cleanup);
  };

  return (
    <div className="relative w-full">
      <textarea
        ref={(node) => {
          innerRef.current = node;
          assignRef(ref, node);
        }}
        style={heightPx !== null ? { height: `${heightPx}px` } : undefined}
        className={`block resize-none ${className}`}
        {...rest}
      />
      <div
        aria-hidden="true"
        data-testid="textarea-resize-edge"
        onPointerDown={handlePointerDown}
        className="absolute right-1 bottom-0 left-1 h-2 cursor-ns-resize touch-none"
      />
    </div>
  );
}
