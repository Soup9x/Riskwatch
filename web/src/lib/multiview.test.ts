import { describe, expect, it } from "vitest";
import {
  addTile,
  changeOf,
  emptyDock,
  fitLayout,
  layoutsFor,
  MAX_TILES,
  multiviewWidth,
  removeTile,
  replaceTile,
  tileSlot,
  type DockState,
  type DockTarget,
} from "./dock";

const ch = (id: number): DockTarget => ({ kind: "channel", id });
const st = (id: number): DockTarget => ({ kind: "stream", id });
const ids = (s: DockState) => s.tiles.map((t) => `${t.kind[0]}${t.id}`).join(",");

describe("multiview tiles", () => {
  it("adds tiles and keeps the sound on the focused one", () => {
    let s = addTile(emptyDock, ch(1));
    expect(s).toMatchObject({ focus: 0, layout: "single" });
    s = addTile(s, ch(2));
    expect(ids(s)).toBe("c1,c2");
    expect(s).toMatchObject({ focus: 0, layout: "2up" });
    s = addTile(s, st(2));
    expect(s.layout).toBe("1+3");
    s = addTile(s, ch(3));
    // A layout that still suits four tiles is kept.
    expect(s.layout).toBe("1+3");
    expect(s.tiles).toHaveLength(MAX_TILES);
    expect(addTile(s, ch(9))).toBe(s);
  });

  it("focuses a target that already plays instead of adding it twice", () => {
    const s = addTile(addTile(emptyDock, ch(1)), ch(2));
    expect(addTile(s, ch(2))).toMatchObject({ focus: 1 });
    expect(ids(addTile(s, ch(2)))).toBe("c1,c2");
  });

  it("replaces a tile and focuses it", () => {
    const s: DockState = {
      tiles: [ch(1), ch(2), ch(3)],
      focus: 0,
      layout: "2x2",
    };
    const r = replaceTile(s, 1, ch(7));
    expect(ids(r)).toBe("c1,c7,c3");
    expect(r).toMatchObject({ focus: 1, layout: "2x2" });
    expect(replaceTile(s, 1, ch(3))).toMatchObject({ focus: 2 });
    expect(ids(replaceTile(emptyDock, 0, ch(4)))).toBe("c4");
  });

  it.each([
    { focus: 2, remove: 2, want: 1 },
    { focus: 0, remove: 0, want: 0 },
    { focus: 2, remove: 0, want: 1 },
    { focus: 0, remove: 2, want: 0 },
  ])("moves focus when removing (focus $focus, remove $remove)", ({ focus, remove, want }) => {
    const s: DockState = {
      tiles: [ch(1), ch(2), ch(3)],
      focus,
      layout: "1+3",
    };
    const r = removeTile(s, remove);
    expect(r.focus).toBe(want);
    expect(r.layout).toBe("1+3");
  });

  it("falls back to a layout that suits the tiles", () => {
    expect(layoutsFor(1)).toEqual(["single"]);
    expect(fitLayout("2x2", 2)).toBe("2up");
    expect(fitLayout("1+3", 2)).toBe("1+3");
    expect(fitLayout("2up", 4)).toBe("2x2");
    expect(removeTile({ tiles: [ch(1), ch(2)], focus: 1, layout: "2up" }, 1)).toMatchObject({ layout: "single", focus: 0 });
  });

  it("says what a change opens and stops", () => {
    expect(changeOf([ch(1), ch(2)], [ch(1), ch(3)])).toEqual({
      tiles: [
        { kind: "channel", id: 1, held: true },
        { kind: "channel", id: 3, held: false },
      ],
      drop: [{ kind: "channel", id: 2 }],
      opens: true,
    });
    expect(changeOf([ch(1), ch(2)], [ch(2)]).opens).toBe(false);
  });

  it("puts the focused tile first and big in 1+3", () => {
    expect(tileSlot("1+3", 2, 2)).toEqual({ span: 3, order: 0 });
    expect(tileSlot("1+3", 0, 2)).toEqual({ span: 1, order: 1 });
    expect(tileSlot("2x2", 3, 0)).toEqual({ span: 1, order: 3 });
  });

  it("keeps the grid inside the viewport", () => {
    expect(multiviewWidth("large", "2up", 2, 3440, 1440)).toBe(1280);
    // 2x2 on a short screen: its height bounds the width.
    expect(multiviewWidth("large", "2x2", 4, 1920, 700)).toBe(Math.floor((700 - 90) / (9 / 16)));
    expect(multiviewWidth("large", "1+3", 4, 1920, 900)).toBe(1080);
    expect(multiviewWidth("small", "2up", 2, 600, 900)).toBe(568);
  });
});
