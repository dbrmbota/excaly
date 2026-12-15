import { CaptureUpdateAction } from "@excalidraw/excalidraw";
import type {
  ExcalidrawElement,
  NonDeletedExcalidrawElement,
} from "@excalidraw/excalidraw/element/types";
import type { ExcalidrawImperativeAPI } from "@excalidraw/excalidraw/types";
import type { FocusResult, ReviewCanvas, TargetLabel } from "@/review/types";

export const NOTES_SIDEBAR_NAME = "excaly-notes";

export interface ReviewCanvasAdapter extends ReviewCanvas {
  attach(api: ExcalidrawImperativeAPI): void;
  detach(): void;
  canHandleShortcut(): boolean;
  describe(
    ids: readonly string[],
    elementsOverride?: readonly ExcalidrawElement[],
  ): ReadonlyMap<string, TargetLabel>;
}

export function describeElements(
  elements: readonly ExcalidrawElement[],
  ids: readonly string[],
): ReadonlyMap<string, TargetLabel> {
  const result = new Map<string, TargetLabel>();
  if (ids.length === 0) {
    return result;
  }

  const byId = new Map<string, NonDeletedExcalidrawElement>();
  const fallbackContainer = new Map<string, string>();
  const containerLabels = new Map<string, string[]>();

  for (const el of elements) {
    if (el.isDeleted) {
      continue;
    }
    byId.set(el.id, el);
    if (el.type !== "text" && Array.isArray(el.boundElements)) {
      for (const bound of el.boundElements) {
        if (bound.type === "text" && !fallbackContainer.has(bound.id)) {
          fallbackContainer.set(bound.id, el.id);
        }
      }
    }
  }

  for (const el of byId.values()) {
    if (el.type !== "text") {
      continue;
    }
    const text = (el.text || el.originalText || "").trim();
    if (!text) {
      continue;
    }
    const containerId =
      el.containerId &&
      el.containerId !== el.id &&
      byId.get(el.containerId)?.type !== "text"
        ? el.containerId
        : fallbackContainer.get(el.id);
    if (!containerId) {
      continue;
    }
    const target = byId.get(containerId);
    if (!target || target.type === "text") {
      continue;
    }
    const list = containerLabels.get(containerId);
    if (list) {
      list.push(text);
    } else {
      containerLabels.set(containerId, [text]);
    }
  }

  for (const id of ids) {
    const el = byId.get(id);
    if (!el) {
      continue;
    }
    let label = "";
    if (el.type === "frame" || el.type === "magicframe") {
      label =
        (typeof el.name === "string" ? el.name.trim() : "") ||
        (containerLabels.get(el.id)?.join(" ") ?? "");
    } else if (el.type === "text") {
      label = (el.text || el.originalText || "").trim();
    } else {
      label = (containerLabels.get(el.id)?.join(" ") ?? "").trim();
    }
    result.set(id, label ? { type: el.type, label } : { type: el.type });
  }

  return result;
}

export function extractSelectedIds(
  selectedElementIds: Readonly<Record<string, boolean>> | undefined,
): readonly string[] {
  if (!selectedElementIds) {
    return [];
  }
  const ids: string[] = [];
  for (const [id, active] of Object.entries(selectedElementIds)) {
    if (active === true && id.trim().length > 0) {
      ids.push(id);
    }
  }
  return ids;
}

export function createReviewCanvas(): ReviewCanvasAdapter {
  let api: ExcalidrawImperativeAPI | null = null;

  return {
    attach(nextApi) {
      api = nextApi;
    },
    detach() {
      api = null;
    },
    canHandleShortcut() {
      if (!api) {
        return false;
      }
      const state = api.getAppState?.();
      if (!state) {
        return true;
      }
      return !(
        state.editingTextElement ||
        state.editingLinearElement ||
        state.activeEmbeddable ||
        state.openMenu ||
        state.openPopup ||
        state.openDialog ||
        state.newElement ||
        state.multiElement ||
        state.selectionElement ||
        state.resizingElement
      );
    },
    selectedIds() {
      if (!api) {
        return [];
      }
      return extractSelectedIds(api.getAppState()?.selectedElementIds);
    },
    describe(ids, elementsOverride) {
      const elements = elementsOverride ?? api?.getSceneElements();
      if (!elements) {
        return new Map();
      }
      return describeElements(elements, ids);
    },
    setNotesOpen(force) {
      api?.toggleSidebar({ name: NOTES_SIDEBAR_NAME, force });
    },
    focus(ids): FocusResult {
      if (!api) {
        return { focused: [], missing: [...ids] };
      }
      const elements = api.getSceneElements();
      const byId = new Map<string, NonDeletedExcalidrawElement>();
      for (const el of elements) {
        if (!el.isDeleted) {
          byId.set(el.id, el);
        }
      }
      const seen = new Set<string>();
      const survivors: NonDeletedExcalidrawElement[] = [];
      const focused: string[] = [];
      const missing: string[] = [];
      for (const id of ids) {
        if (id.trim().length === 0 || seen.has(id)) {
          continue;
        }
        seen.add(id);
        const el = byId.get(id);
        if (el) {
          survivors.push(el);
          focused.push(id);
        } else {
          missing.push(id);
        }
      }
      if (survivors.length === 0) {
        return { focused: [], missing };
      }
      const selectedElementIds: Record<string, true> = {};
      for (const id of focused) {
        selectedElementIds[id] = true;
      }
      api.updateScene({
        appState: {
          selectedElementIds,
          selectedGroupIds: {},
          editingGroupId: null,
          selectedLinearElement: null,
          editingLinearElement: null,
        },
        captureUpdate: CaptureUpdateAction.NEVER,
      });
      api.scrollToContent(survivors, { animate: false });
      return { focused, missing };
    },
    showSelectionHint() {
      api?.setToast({
        message: "Select an element to add a note",
        closable: true,
      });
    },
  };
}
