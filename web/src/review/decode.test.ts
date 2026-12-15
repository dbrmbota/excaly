import { describe, expect, it } from "vitest";
import { decodeNote, decodeNotesFrame, decodeNotesList } from "@/review/decode";

const validNote = {
  id: "note-1",
  elementIds: ["el-1"],
  body: "Clarify label",
  createdAt: "2026-01-01T00:00:00Z",
};

describe("decodeNote", () => {
  it("accepts a valid note with multiple element IDs", () => {
    const note = decodeNote({
      ...validNote,
      elementIds: ["el-1", "el-2"],
    });
    expect(note).toEqual({
      ...validNote,
      elementIds: ["el-1", "el-2"],
    });
  });

  it.each([
    ["null", null],
    ["array", []],
    ["empty id", { ...validNote, id: "" }],
    ["spaced id", { ...validNote, id: " note-1 " }],
    ["slash in id", { ...validNote, id: "a/b" }],
    ["backslash in id", { ...validNote, id: "a\\b" }],
    ["empty elementIds", { ...validNote, elementIds: [] }],
    ["blank elementId", { ...validNote, elementIds: ["el-1", "  "] }],
    ["non-string elementId", { ...validNote, elementIds: [123] }],
    ["blank body", { ...validNote, body: "   \n\t" }],
    [
      "missing body",
      { id: "n1", elementIds: ["e1"], createdAt: "2026-01-01T00:00:00Z" },
    ],
    ["blank createdAt", { ...validNote, createdAt: " " }],
  ])("rejects %s", (_label, candidate) => {
    expect(decodeNote(candidate)).toBeNull();
  });
});

describe("decodeNotesList", () => {
  it("accepts an empty array and preserves order", () => {
    expect(decodeNotesList({ notes: [] })).toEqual([]);
    const second = { ...validNote, id: "note-2", body: "Second" };
    expect(decodeNotesList({ notes: [second, validNote] })).toEqual([
      second,
      validNote,
    ]);
  });

  it("rejects duplicate note IDs and non-array notes", () => {
    expect(decodeNotesList({ notes: [validNote, validNote] })).toBeNull();
    expect(decodeNotesList({ notes: null })).toBeNull();
    expect(decodeNotesList([])).toBeNull();
  });
});

describe("decodeNotesFrame", () => {
  it("decodes valid notes frames, error frames, and invalid payloads", () => {
    expect(decodeNotesFrame(JSON.stringify({ notes: [validNote] }))).toEqual({
      kind: "notes",
      notes: [validNote],
    });
    expect(
      decodeNotesFrame(JSON.stringify({ error: "notes unavailable" })),
    ).toEqual({
      kind: "error",
      message: "notes unavailable",
    });
    expect(decodeNotesFrame(JSON.stringify({ error: "  " }))).toEqual({
      kind: "error",
      message: "Notes unavailable",
    });
    expect(decodeNotesFrame("{bad json")).toEqual({ kind: "invalid" });
    expect(decodeNotesFrame(123)).toEqual({ kind: "invalid" });
    expect(
      decodeNotesFrame(JSON.stringify({ notes: [validNote, validNote] })),
    ).toEqual({
      kind: "invalid",
    });
  });
});
