import { createContext, useContext } from "react";

/** What the floating player plays: a channel, or one feed of a sports event. */
export type DockTarget = { kind: "channel"; id: number; title?: string } | { kind: "stream"; id: number; title?: string };

/** How the floating player is shown. "tab" keeps it playing as a small bar at the bottom. */
export type DockMode = "large" | "small" | "tab";

export type Dock = {
  target: DockTarget | null;
  open: (t: DockTarget) => void;
  close: () => void;
};

export const DockContext = createContext<Dock>({ target: null, open: () => undefined, close: () => undefined });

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
  return { x: Math.min(Math.max(p.x, margin), maxX), y: Math.min(Math.max(p.y, margin), maxY) };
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
