import { createContext, useContext } from "react";

/** What the floating player plays: a channel, or one feed of a sports event. */
export type DockTarget = { kind: "channel"; id: number; title?: string } | { kind: "stream"; id: number; title?: string };

/** How the floating player is shown. "tab" keeps it playing as a small bar at the bottom. */
export type DockMode = "large" | "small" | "tab";

/** Multiview layouts: one tile, two side by side, one big over up to three
 * small ones, or a 2×2 grid. */
export type Layout = "single" | "2up" | "1+3" | "2x2";

/** The most tiles multiview plays at once. */
export const MAX_TILES = 4;

/** What the floating player holds: up to four tiles, the focused one (its
 * sound plays, the others are muted) and the layout. */
export type DockState = { tiles: DockTarget[]; focus: number; layout: Layout };

export const emptyDock: DockState = { tiles: [], focus: 0, layout: "single" };

export type Dock = {
  /** The focused tile, or null when nothing plays. */
  target: DockTarget | null;
  tiles: DockTarget[];
  focus: number;
  layout: Layout;
  /** Plays t in the focused tile (or alone when nothing plays). */
  open: (t: DockTarget) => void;
  /** Adds t as another multiview tile. */
  add: (t: DockTarget) => void;
  /** Plays t in tile i instead. */
  replace: (i: number, t: DockTarget) => void;
  remove: (i: number) => void;
  setFocus: (i: number) => void;
  setLayout: (l: Layout) => void;
  close: () => void;
};

const noop = () => undefined;
export const DockContext = createContext<Dock>({
  target: null,
  tiles: [],
  focus: 0,
  layout: "single",
  open: noop,
  add: noop,
  replace: noop,
  remove: noop,
  setFocus: noop,
  setLayout: noop,
  close: noop,
});

/** useDock opens and closes the floating player that stays up across pages. */
export function useDock(): Dock {
  return useContext(DockContext);
}

/** watchPath is the dedicated player page for a target (used to pop out). */
export function watchPath(t: Pick<DockTarget, "kind" | "id">): string {
  return t.kind === "stream" ? `/watch/stream/${t.id}` : `/watch/${t.id}`;
}

/** sameTarget reports whether two targets play the same thing. */
export function sameTarget(a: DockTarget | null, b: DockTarget | null): boolean {
  return !!a && !!b && a.kind === b.kind && a.id === b.id;
}

export type Point = { x: number; y: number };

/** clampPosition keeps a box of size w×h fully inside the viewport with a margin. */
export function clampPosition(p: Point, w: number, h: number, vw: number, vh: number, margin = 8): Point {
  const maxX = Math.max(margin, vw - w - margin);
  const maxY = Math.max(margin, vh - h - margin);
  return {
    x: Math.min(Math.max(p.x, margin), maxX),
    y: Math.min(Math.max(p.y, margin), maxY),
  };
}

/** dockWidth is the floating window's width for a mode on a viewport. */
export function dockWidth(mode: DockMode, vw: number): number {
  const want = mode === "small" ? 400 : 720;
  return Math.max(280, Math.min(want, vw - 32));
}

/** opensInNewTab reports whether a click on a link was meant for a new tab or window. */
export function opensInNewTab(e: { button: number; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean }): boolean {
  return e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey;
}

/** layoutsFor lists the layouts that suit n tiles, the default first. */
export function layoutsFor(n: number): Layout[] {
  if (n <= 1) return ["single"];
  if (n === 2) return ["2up", "1+3"];
  if (n === 3) return ["1+3", "2x2"];
  return ["2x2", "1+3"];
}

/** fitLayout keeps a chosen layout while it suits the number of tiles. */
export function fitLayout(l: Layout, n: number): Layout {
  const ok = layoutsFor(n);
  return ok.includes(l) ? l : (ok[0] ?? "single");
}

const withTiles = (s: DockState, tiles: DockTarget[], focus: number): DockState => ({
  tiles,
  focus: tiles.length === 0 ? 0 : Math.min(Math.max(focus, 0), tiles.length - 1),
  layout: fitLayout(s.layout, tiles.length),
});

/** addTile adds a tile, keeping the sound on the focused one. A target
 * already playing is focused instead; a full multiview is left alone. */
export function addTile(s: DockState, t: DockTarget): DockState {
  const at = s.tiles.findIndex((x) => sameTarget(x, t));
  if (at >= 0) return { ...s, focus: at };
  if (s.tiles.length >= MAX_TILES) return s;
  return withTiles(s, [...s.tiles, t], s.tiles.length === 0 ? 0 : s.focus);
}

/** replaceTile plays t in tile i and focuses it. When t already plays in
 * another tile, that tile is focused and tile i is left alone. */
export function replaceTile(s: DockState, i: number, t: DockTarget): DockState {
  if (s.tiles.length === 0) return withTiles(s, [t], 0);
  const at = s.tiles.findIndex((x) => sameTarget(x, t));
  if (at >= 0) return { ...s, focus: at };
  const tiles = s.tiles.slice();
  tiles[Math.min(Math.max(i, 0), tiles.length - 1)] = t;
  return withTiles(s, tiles, i);
}

/** removeTile stops tile i; the sound moves to the tile before it when it
 * was focused. */
export function removeTile(s: DockState, i: number): DockState {
  if (i < 0 || i >= s.tiles.length) return s;
  const tiles = s.tiles.filter((_, j) => j !== i);
  const focus = s.focus > i || (s.focus === i && i > 0) ? s.focus - 1 : s.focus;
  return withTiles(s, tiles, focus);
}

/** changeOf lists what a change starts and stops: what the next state
 * plays (held = already playing now), and what it stops. */
export function changeOf(
  cur: DockTarget[],
  next: DockTarget[],
): {
  tiles: { kind: DockTarget["kind"]; id: number; held: boolean }[];
  drop: { kind: DockTarget["kind"]; id: number }[];
  opens: boolean;
} {
  const tiles = next.map((t) => ({
    kind: t.kind,
    id: t.id,
    held: cur.some((c) => sameTarget(c, t)),
  }));
  const drop = cur.filter((c) => !next.some((t) => sameTarget(c, t))).map((c) => ({ kind: c.kind, id: c.id }));
  return { tiles, drop, opens: tiles.some((t) => !t.held) };
}

/** layoutRatio is the grid's height over its width (16:9 tiles). */
export function layoutRatio(l: Layout, n: number): number {
  const r = 9 / 16;
  switch (l) {
    case "2up":
      return r / 2;
    case "1+3":
      return n > 1 ? r + r / 3 : r;
    case "2x2":
      return r;
    default:
      return r;
  }
}

/** multiviewWidth is the window's width for several tiles: wide, but short
 * enough that the whole grid fits the viewport's height. */
export function multiviewWidth(mode: DockMode, l: Layout, n: number, vw: number, vh: number): number {
  const want = mode === "small" ? 720 : 1280;
  // Title bar, padding and gaps take about 70 px of height.
  const byHeight = (vh - 90) / layoutRatio(l, n);
  return Math.max(320, Math.floor(Math.min(want, vw - 32, byHeight)));
}

/** tileSlot places tile i in a layout: its CSS grid span and visual order.
 * In 1+3 the focused tile is the big one; the DOM order never changes, so
 * players are never remounted. */
export function tileSlot(l: Layout, i: number, focus: number): { span: 1 | 2 | 3; order: number } {
  if (l === "1+3") return i === focus ? { span: 3, order: 0 } : { span: 1, order: i + 1 };
  return { span: 1, order: i };
}

/** layoutLabel names a layout for buttons. */
export function layoutLabel(l: Layout): string {
  return {
    single: "Single",
    "2up": "Side by side",
    "1+3": "1 + small",
    "2x2": "2 × 2",
  }[l];
}

/** PHONE matches screens where the player is a full-screen sheet with a mini
 * bar instead of a floating window: narrow windows, and phones turned sideways. */
export const PHONE = "(max-width: 639px), (pointer: coarse) and (max-height: 500px)";

/** PHONE_LANDSCAPE: a phone turned sideways, where the open player fills the screen. */
export const PHONE_LANDSCAPE = "(orientation: landscape) and (max-height: 500px)";

/** phoneGrid lays out multiview on a phone: two tiles stacked, three or four
 * in two columns (three get an "Add a game" slot to fill the grid). */
export function phoneGrid(n: number): { cols: 1 | 2; placeholders: number } {
  if (n <= 2) return { cols: 1, placeholders: 0 };
  return { cols: 2, placeholders: n === 3 ? 1 : 0 };
}

/** pageWidth is the layout width without a scrollbar or anything that
 * overflows it, so a floating window sized from it can't widen the page. */
export function pageWidth(): number {
  return document.documentElement.clientWidth || window.innerWidth;
}

/** Box is the floating window's rectangle in viewport pixels. */
export type Box = { x: number; y: number; w: number; h: number };

/** ResizeEdge is the edge or corner of the floating window being dragged. */
export type ResizeEdge = "l" | "r" | "tl" | "tr" | "bl" | "br";

/** MIN_DOCK_WIDTH is the narrowest the floating window can be made. */
export const MIN_DOCK_WIDTH = 280;

/**
 * resizeBox is the window's new place and width while an edge or corner is
 * dragged by (dx, dy) from start. Only the width is chosen: the picture keeps
 * its 16:9 shape, so the height follows by ratio (height over width of the
 * player grid). The opposite edge or corner stays put. Corners follow
 * whichever of the two moves asks for the bigger change. The window never
 * grows past the viewport (vw × vh, minus margin on every side).
 */
export function resizeBox(edge: ResizeEdge, start: Box, dx: number, dy: number, ratio: number, vw: number, vh: number, margin = 8): Box {
  const left = edge.includes("l");
  const top = edge.startsWith("t");
  const byX = left ? -dx : dx;
  let dw = byX;
  if (edge.length === 2) {
    const byY = (top ? -dy : dy) / ratio;
    if (Math.abs(byY) > Math.abs(byX)) dw = byY;
  }
  // Room to grow: sideways up to the far viewport edge from the fixed side,
  // downwards or upwards likewise.
  const roomW = left ? start.x + start.w - margin : vw - margin - start.x;
  const roomH = top ? start.y + start.h - margin : vh - margin - start.y;
  const maxW = Math.min(roomW, start.w + (roomH - start.h) / ratio);
  const w = Math.round(Math.max(MIN_DOCK_WIDTH, Math.min(start.w + dw, Math.max(MIN_DOCK_WIDTH, maxW))));
  const h = start.h + (w - start.w) * ratio;
  return {
    x: left ? start.x + start.w - w : start.x,
    y: top ? start.y + start.h - h : start.y,
    w,
    h,
  };
}

/** fitWidth limits a chosen window width to what the viewport can show:
 * the grid (ratio = height over width) plus chrome px of title bar and
 * padding must fit the viewport's height. */
export function fitWidth(want: number, ratio: number, vw: number, vh: number, chrome = 70): number {
  const byHeight = (vh - 16 - chrome) / ratio;
  return Math.max(MIN_DOCK_WIDTH, Math.floor(Math.min(want, vw - 16, byHeight)));
}
