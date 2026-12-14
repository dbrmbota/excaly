import type { AppState } from "@excalidraw/excalidraw/types";
import { useCallback, useEffect, useRef } from "react";
import type { SelectionApiClient } from "@/selection/api";
import { createSelectionApiClient } from "@/selection/api";
import { SelectionReporter } from "@/selection/reporter";

export function useSelectionReporter(
  api?: SelectionApiClient,
): (appState: AppState) => void {
  const reporterRef = useRef<SelectionReporter | null>(null);
  if (reporterRef.current === null) {
    reporterRef.current = new SelectionReporter(
      api ?? createSelectionApiClient(),
    );
  }
  const reporter = reporterRef.current;

  useEffect(() => {
    reporter.activate();
    return () => reporter.deactivate();
  }, [reporter]);

  return useCallback(
    (appState: AppState) => reporter.report(appState),
    [reporter],
  );
}
