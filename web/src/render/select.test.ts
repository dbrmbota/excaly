import { describe, expect, it } from "vitest";
import {
  ids,
  type RawElement,
  rawElement,
  rawText,
  restored,
} from "@/test/elements";
import { selectForExport } from "./select";

function labeledShape(): RawElement[] {
  return [
    rawElement("rectangle", "box", {
      boundElements: [
        { type: "text", id: "label" },
        { type: "arrow", id: "arrow" },
      ],
    }),
    rawText("label", "Box", { containerId: "box" }),
    rawElement("ellipse", "other", {
      x: 300,
      boundElements: [{ type: "arrow", id: "arrow" }],
    }),
    rawElement("arrow", "arrow", {
      points: [
        [0, 0],
        [200, 0],
      ],
      startBinding: { elementId: "box", focus: 0, gap: 1 },
      endBinding: { elementId: "other", focus: 0, gap: 1 },
    }),
    rawElement("diamond", "marker", { x: 900 }),
  ];
}

describe("selectForExport", () => {
  it("returns every live element for a full-scene export", () => {
    const elements = restored(labeledShape());
    const selection = selectForExport(elements, {});
    expect(ids(selection.elements)).toEqual(ids(elements));
    expect(selection.exportingFrame).toBeNull();
  });

  it("treats an empty scene and empty ID list as a full export", () => {
    expect(selectForExport([], {}).elements).toEqual([]);
    expect(
      selectForExport(restored(labeledShape()), { elementIds: [] }).elements,
    ).toHaveLength(5);
  });

  describe("frame", () => {
    const scene = () =>
      restored([
        rawElement("frame", "frame-a", { name: "Architecture" }),
        rawElement("magicframe", "frame-b", { name: "  Sketch  ", x: 500 }),
        rawElement("frame", "frame-c", { name: "dup" }),
        rawElement("frame", "frame-d", { name: "DUP" }),
        rawElement("frame", "unnamed", { name: null }),
        rawElement("rectangle", "inside", { frameId: "frame-a" }),
        rawElement("rectangle", "outside", { x: 2000 }),
      ]);

    it("keeps all elements and passes the frame for SDK clipping", () => {
      const elements = scene();
      const selection = selectForExport(elements, { frame: "frame-a" });
      expect(ids(selection.elements)).toEqual(ids(elements));
      expect(selection.exportingFrame?.id).toBe("frame-a");
      expect(selection.exportingFrame).toBe(
        elements.find((e) => e.id === "frame-a"),
      );
    });

    it("prefers an exact ID over names", () => {
      const elements = restored([
        rawElement("frame", "target", { name: "Other" }),
        rawElement("frame", "other", { name: "target" }),
      ]);
      expect(
        selectForExport(elements, { frame: "target" }).exportingFrame?.id,
      ).toBe("target");
    });

    it("matches a unique trimmed case-insensitive name, including magic frames", () => {
      expect(
        selectForExport(scene(), { frame: " architecture " }).exportingFrame
          ?.id,
      ).toBe("frame-a");
      expect(
        selectForExport(scene(), { frame: "SKETCH" }).exportingFrame?.id,
      ).toBe("frame-b");
    });

    it("rejects missing, blank, ambiguous and non-frame queries", () => {
      expect(() => selectForExport(scene(), { frame: "nope" })).toThrow(
        'frame "nope" not found',
      );
      expect(() => selectForExport(scene(), { frame: "   " })).toThrow(
        "not found",
      );
      expect(() => selectForExport(scene(), { frame: "inside" })).toThrow(
        "not found",
      );
      expect(() => selectForExport(scene(), { frame: "dup" })).toThrow(
        'frame "dup" is ambiguous (2 matches); specify frame ID',
      );
    });

    it("does not match deleted frames", () => {
      const elements = restored([
        rawElement("frame", "gone", { name: "Gone", isDeleted: true }),
      ]);
      expect(() => selectForExport(elements, { frame: "gone" })).toThrow(
        "not found",
      );
    });
  });

  describe("elementIds", () => {
    it("includes bound text of a requested container and keeps scene order", () => {
      const selection = selectForExport(restored(labeledShape()), {
        elementIds: ["marker", "box"],
      });
      expect(ids(selection.elements)).toEqual(["box", "label", "marker"]);
      expect(selection.exportingFrame).toBeNull();
    });

    it("includes text found only through containerId", () => {
      const selection = selectForExport(
        restored([
          rawElement("rectangle", "box"),
          rawText("label", "Box", { containerId: "box" }),
        ]),
        { elementIds: ["box"] },
      );
      expect(ids(selection.elements)).toEqual(["box", "label"]);
    });

    it("includes text found only through the text binding", () => {
      const elements = restored([
        rawElement("rectangle", "box", {
          boundElements: [{ type: "text", id: "label" }],
        }),
        rawText("label", "Box"),
      ]);
      expect(
        ids(selectForExport(elements, { elementIds: ["box"] }).elements),
      ).toEqual(["box", "label"]);
    });

    it("does not expand groups, connectors, parents or frame children", () => {
      const elements = restored([
        rawElement("frame", "frame", { name: "F" }),
        rawElement("rectangle", "child", { frameId: "frame", groupIds: ["g"] }),
        rawElement("rectangle", "peer", { groupIds: ["g"] }),
        ...labeledShape().filter((e) => e.id !== "marker"),
      ]);
      expect(
        ids(selectForExport(elements, { elementIds: ["child"] }).elements),
      ).toEqual(["child"]);
      expect(
        ids(selectForExport(elements, { elementIds: ["box"] }).elements),
      ).toEqual(["box", "label"]);
      expect(
        ids(selectForExport(elements, { elementIds: ["arrow"] }).elements),
      ).toEqual(["arrow"]);
      expect(
        ids(selectForExport(elements, { elementIds: ["label"] }).elements),
      ).toEqual(["label"]);
    });

    it("repairs bindings and references that point outside the crop", () => {
      const elements = restored([
        rawElement("frame", "frame", { name: "F" }),
        ...labeledShape().map((e) =>
          e.id === "box" ? { ...e, frameId: "frame" } : e,
        ),
      ]);
      const crop = selectForExport(elements, {
        elementIds: ["box", "arrow", "label"],
      });
      const byId = new Map(crop.elements.map((e) => [e.id, e]));

      expect(byId.get("box")?.frameId).toBeNull();
      expect(
        byId
          .get("box")
          ?.boundElements?.map((b) => b.id)
          .sort(),
      ).toEqual(["arrow", "label"]);
      const arrow = byId.get("arrow") as unknown as {
        startBinding: { elementId: string } | null;
        endBinding: { elementId: string } | null;
      };
      expect(arrow.startBinding?.elementId).toBe("box");
      expect(arrow.endBinding).toBeNull();
    });

    it("clears a crop's dangling container reference and stale bound entries", () => {
      const elements = restored(labeledShape());
      const textOnly = selectForExport(elements, {
        elementIds: ["label"],
      }).elements;
      expect(
        (textOnly[0] as unknown as { containerId: string | null }).containerId,
      ).toBeNull();

      const shapeOnly = selectForExport(elements, {
        elementIds: ["other"],
      }).elements;
      expect(shapeOnly[0].boundElements ?? []).toEqual([]);
    });

    it("does not mutate the source elements", () => {
      const elements = restored(labeledShape());
      const before = JSON.stringify(elements);
      selectForExport(elements, { elementIds: ["label"] });
      expect(JSON.stringify(elements)).toBe(before);
    });

    it("requires every requested ID to be live", () => {
      const elements = restored([
        ...labeledShape(),
        rawElement("rectangle", "deleted", { isDeleted: true }),
      ]);
      expect(() =>
        selectForExport(elements, {
          elementIds: ["box", "missing", "deleted"],
        }),
      ).toThrow("elements not found: missing, deleted");
    });

    it("keeps freehand strokes", () => {
      const elements = restored([
        rawElement("freedraw", "stroke", {
          points: [
            [0, 0],
            [10, 10],
          ],
          pressures: [0.5, 0.5],
          simulatePressure: false,
        }),
        rawElement("rectangle", "box"),
      ]);
      expect(
        ids(selectForExport(elements, { elementIds: ["stroke"] }).elements),
      ).toEqual(["stroke"]);
    });
  });

  it("rejects combining a frame with element IDs", () => {
    expect(() =>
      selectForExport([], { frame: "f", elementIds: ["a"] }),
    ).toThrow("cannot be combined");
  });
});
