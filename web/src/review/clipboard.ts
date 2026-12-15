import type { Note, Verdict } from "@/review/types";

export const STALE_REVIEW_WARNING =
  "WARNING: Last known notes; may be out of date.";

const VERDICT_LABELS: Record<Verdict, string> = {
  approved: "Approved",
  approved_with_notes: "Approved with notes",
  changes_requested: "Changes requested",
};

export function escapeControlsAndLineSeparators(jsonText: string): string {
  let out = "";
  for (let i = 0; i < jsonText.length; i += 1) {
    const code = jsonText.charCodeAt(i);
    if (
      (code >= 0x00 && code <= 0x1f) ||
      (code >= 0x7f && code <= 0x9f) ||
      code === 0x2028 ||
      code === 0x2029
    ) {
      out += `\\u${code.toString(16).padStart(4, "0")}`;
    } else {
      out += jsonText[i];
    }
  }
  return out;
}

export function quoteUntrustedText(value: string): string {
  return escapeControlsAndLineSeparators(JSON.stringify(value));
}

export function formatReviewForClipboard(input: {
  readonly verdict: Verdict;
  readonly globalNote: string;
  readonly notes: readonly Note[];
  readonly stale: boolean;
  readonly provenance?: "current" | "attempt";
}): string {
  const lines: string[] = [];
  if (input.stale) {
    lines.push(STALE_REVIEW_WARNING);
  }
  if (input.provenance === "attempt") {
    lines.push(
      "Attempt: Frozen submitted review attempt (live notes may differ).",
    );
  }
  lines.push(`Verdict: ${VERDICT_LABELS[input.verdict]} (${input.verdict})`);
  lines.push(`Global note: ${quoteUntrustedText(input.globalNote)}`);
  lines.push(`Notes (${input.notes.length}):`);
  input.notes.forEach((note, index) => {
    const targets = escapeControlsAndLineSeparators(
      JSON.stringify(note.elementIds),
    );
    const body = quoteUntrustedText(note.body);
    lines.push(`${index + 1}. targets=${targets} body=${body}`);
  });
  return lines.join("\n");
}
