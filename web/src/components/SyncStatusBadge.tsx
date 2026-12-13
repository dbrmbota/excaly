import type { ReactElement } from "react";
import { useSyncExternalStore } from "react";
import { ChromePill } from "@/components/ui/ChromePill";
import type { ChromeTone } from "@/components/ui/tone";
import type { SyncSnapshot, SyncSnapshotStore } from "@/sync/controller";

export type SyncBadgeKey =
  | "disconnected"
  | "reconnecting"
  | "save-error"
  | "sync-error"
  | "paused"
  | "saving"
  | "saved"
  | "connecting"
  | "connected";

export interface SyncBadgeState {
  readonly key: SyncBadgeKey;
  readonly label: string;
  readonly tone: ChromeTone;
  readonly pulse: boolean;
}

export function deriveSyncBadgeState(snapshot: SyncSnapshot): SyncBadgeState {
  if (snapshot.connectionStatus === "disconnected") {
    return badgeState("disconnected", "Disconnected", "danger", false);
  }
  if (snapshot.connectionStatus === "reconnecting") {
    return badgeState("reconnecting", "Reconnecting", "warning", true);
  }
  if (snapshot.saveStatus === "error") {
    return badgeState("save-error", "Save failed", "danger", false);
  }
  if (snapshot.phase === "error") {
    return badgeState("sync-error", "Sync error", "danger", false);
  }
  if (snapshot.saveStatus === "saving") {
    return badgeState("saving", "Saving", "info", true);
  }
  if (snapshot.phase === "invalid") {
    return badgeState("paused", "Sync paused", "warning", false);
  }
  if (snapshot.saveStatus === "pending") {
    return badgeState("saving", "Saving", "info", true);
  }
  if (snapshot.saveStatus === "saved") {
    return badgeState("saved", "Saved", "success", false);
  }
  if (
    snapshot.connectionStatus === "connecting" ||
    snapshot.phase === "loading"
  ) {
    return badgeState("connecting", "Connecting", "neutral", true);
  }
  return badgeState("connected", "Connected", "success", false);
}

function badgeState(
  key: SyncBadgeKey,
  label: string,
  tone: ChromeTone,
  pulse: boolean,
): SyncBadgeState {
  return { key, label, tone, pulse };
}

interface SyncStatusBadgeProps {
  readonly store: SyncSnapshotStore;
}

export function SyncStatusBadge({ store }: SyncStatusBadgeProps): ReactElement {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const state = deriveSyncBadgeState(snapshot);
  return (
    <ChromePill
      tone={state.tone}
      active={state.pulse}
      data-testid="sync-status-badge"
      data-status={state.key}
      data-revision={String(snapshot.revision ?? "")}
    >
      {state.label}
    </ChromePill>
  );
}
