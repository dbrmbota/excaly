import type { Note } from "@/review/types";

export type DecodedNotesFrame =
  | { readonly kind: "notes"; readonly notes: readonly Note[] }
  | { readonly kind: "error"; readonly message: string }
  | { readonly kind: "invalid" };

export function isValidNoteId(id: unknown): id is string {
  return (
    typeof id === "string" &&
    id.length > 0 &&
    id.trim() === id &&
    !/[\s/\\]/.test(id)
  );
}

export function decodeNote(value: unknown): Note | null {
  const note = value as Partial<Note> | null | undefined;
  if (
    !note ||
    !isValidNoteId(note.id) ||
    !Array.isArray(note.elementIds) ||
    note.elementIds.length === 0 ||
    note.elementIds.some((id) => typeof id !== "string" || id.trim() === "") ||
    typeof note.body !== "string" ||
    note.body.trim() === "" ||
    typeof note.createdAt !== "string" ||
    note.createdAt.trim() === ""
  ) {
    return null;
  }
  return {
    id: note.id,
    elementIds: [...note.elementIds],
    body: note.body,
    createdAt: note.createdAt,
  };
}

export function decodeNotesList(value: unknown): readonly Note[] | null {
  const list = (value as { notes?: unknown } | null | undefined)?.notes;
  if (!Array.isArray(list)) {
    return null;
  }
  const seen = new Set<string>();
  const notes: Note[] = [];
  for (const item of list) {
    const note = decodeNote(item);
    if (note === null || seen.has(note.id)) {
      return null;
    }
    seen.add(note.id);
    notes.push(note);
  }
  return notes;
}

export function decodeNotesFrame(data: unknown): DecodedNotesFrame {
  if (typeof data !== "string") {
    return { kind: "invalid" };
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(data);
  } catch {
    return { kind: "invalid" };
  }
  const notes = decodeNotesList(parsed);
  if (notes !== null) {
    return { kind: "notes", notes };
  }
  const body = parsed as
    | { error?: unknown; notes?: unknown }
    | null
    | undefined;
  if (typeof body?.error === "string" && !("notes" in body)) {
    return {
      kind: "error",
      message: body.error.trim() || "Notes unavailable",
    };
  }
  return { kind: "invalid" };
}
