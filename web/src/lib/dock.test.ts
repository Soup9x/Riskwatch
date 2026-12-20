import { describe, expect, it } from "vitest";
import { clampPosition, dockWidth, fitWidth, MIN_DOCK_WIDTH, opensInNewTab, phoneGrid, resizeBox, sameTarget, watchPath } from "./dock";

describe("dock", () => {
  it("builds the pop-out path", () => {
    expect(watchPath({ kind: "channel", id: 7 })).toBe("/watch/7");
    expect(watchPath({ kind: "stream", id: 9 })).toBe("/watch/stream/9");
  });

  it("compares targets by kind and id", () => {
    expect(sameTarget({ kind: "channel", id: 1 }, { kind: "channel", id: 1, title: "x" })).toBe(true);
    expect(sameTarget({ kind: "channel", id: 1 }, { kind: "stream", id: 1 })).toBe(false);
    expect(sameTarget(null, { kind: "channel", id: 1 })).toBe(false);
  });

  it.each([
    { p: { x: -50, y: -50 }, want: { x: 8, y: 8 } },
    { p: { x: 5000, y: 5000 }, want: { x: 1000 - 300 - 8, y: 800 - 200 - 8 } },
    { p: { x: 100, y: 120 }, want: { x: 100, y: 120 } },
  ])("clamps $p into the viewport", ({ p, want }) => {
    expect(clampPosition(p, 300, 200, 1000, 800)).toEqual(want);
  });

  it("keeps a box larger than the viewport at the margin", () => {
    expect(clampPosition({ x: 40, y: 40 }, 2000, 2000, 1000, 800)).toEqual({ x: 8, y: 8 });
  });

  it("sizes the window to the viewport", () => {
    expect(dockWidth("large", 1920)).toBe(720);
    expect(dockWidth("small", 1920)).toBe(400);
    expect(dockWidth("large", 500)).toBe(468);
    expect(dockWidth("small", 200)).toBe(280);
  });

  it("leaves modified clicks to the browser", () => {
    const plain = { button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false };
    expect(opensInNewTab(plain)).toBe(false);
    expect(opensInNewTab({ ...plain, ctrlKey: true })).toBe(true);
    expect(opensInNewTab({ ...plain, button: 1 })).toBe(true);
  });
});

describe("phoneGrid", () => {
  it.each([
    [1, { cols: 1, placeholders: 0 }],
    [2, { cols: 1, placeholders: 0 }],
    [3, { cols: 2, placeholders: 1 }],
    [4, { cols: 2, placeholders: 0 }],
  ])("%i tiles", (n, want) => {
    expect(phoneGrid(n)).toEqual(want);
  });
});

describe("resizeBox", () => {
  const r = 9 / 16;
  const start = { x: 100, y: 100, w: 640, h: 420 };
  it("grows from the right edge, keeping the left edge and top", () => {
    expect(resizeBox("r", start, 160, 0, r, 1920, 1080)).toEqual({ x: 100, y: 100, w: 800, h: 420 + 160 * r });
  });
  it("grows from the left edge, keeping the right edge", () => {
    const b = resizeBox("l", start, -80, 0, r, 1920, 1080);
    expect(b.w).toBe(720);
    expect(b.x + b.w).toBe(740);
    // Only 92 px of room to the left (8 px margin).
    expect(resizeBox("l", start, -500, 0, r, 1920, 1080).w).toBe(732);
  });
  it("keeps the bottom-right corner when the top-left corner is dragged", () => {
    const b = resizeBox("tl", start, 0, 90, r, 1920, 1080);
    expect(b.w).toBe(480);
    expect(b.x + b.w).toBe(740);
    expect(b.y + b.h).toBeCloseTo(520);
  });
  it("never goes under the minimum or past the viewport", () => {
    expect(resizeBox("br", start, -1000, 0, r, 1920, 1080).w).toBe(MIN_DOCK_WIDTH);
    const big = resizeBox("br", start, 5000, 0, r, 1920, 1080);
    expect(big.y + big.h).toBeLessThanOrEqual(1080 - 8);
    expect(resizeBox("r", start, 5000, 0, r, 900, 5000).w).toBe(900 - 8 - 100);
  });
});

describe("fitWidth", () => {
  it("keeps a chosen width that fits and shrinks one that doesn't", () => {
    expect(fitWidth(900, 9 / 16, 1920, 1080)).toBe(900);
    expect(fitWidth(1800, 9 / 16, 1920, 1080)).toBe(Math.floor((1080 - 86) / (9 / 16)));
    expect(fitWidth(1800, 9 / 16, 1000, 2000)).toBe(984);
    expect(fitWidth(100, 9 / 16, 1000, 1000)).toBe(MIN_DOCK_WIDTH);
  });
});
