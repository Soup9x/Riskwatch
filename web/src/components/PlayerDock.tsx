import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";
import { useChannel, useConnections, useMyOutputs, usePlanWatch, useWatchPlans } from "../api/queries";
import type { WatchPlan, WatchPlanRequest } from "../api/types";
import {
  addTile,
  changeOf,
  clampPosition,
  DockContext,
  dockWidth,
  emptyDock,
  layoutLabel,
  layoutRatio,
  layoutsFor,
  MAX_TILES,
  multiviewWidth,
  removeTile,
  replaceTile,
  sameTarget,
  tileSlot,
  watchPath,
  type Dock,
  type DockMode,
  type DockState,
  type DockTarget,
  type Layout,
  type Point,
} from "../lib/dock";
import { playLinks } from "../lib/play";
import { stepLive, watchTargetOf } from "../lib/sports";
import { useLiveNow } from "../lib/sportsHooks";
import { CastButtons, CastView } from "./Cast";
import { ChannelSwitcher } from "./ChannelSwitcher";
import {
  CloseIcon,
  ExitFullscreenIcon,
  FullscreenIcon,
  GridIcon,
  GrowIcon,
  MinimizeIcon,
  NextIcon,
  PlusIcon,
  PopOutIcon,
  PrevIcon,
  RestoreIcon,
  ShrinkIcon,
  SoundIcon,
  SwitchIcon,
} from "./icons";
import { LivePlayer } from "./LivePlayer";
import { Button, LiveBadge } from "./ui";

const SIZE_KEY = "riskwatch.player.size";

function savedSize(): Exclude<DockMode, "tab"> {
  try {
    return localStorage.getItem(SIZE_KEY) === "small" ? "small" : "large";
  } catch {
    return "large";
  }
}

const tileKey = (t: Pick<DockTarget, "kind" | "id">) => `${t.kind}:${t.id}`;

/** A change that would go over a connection or stream limit, held until
 * the user picks how to make room. full: multiview already has 4 tiles. */
type Pending = {
  cur: DockState;
  next: DockState;
  plan: WatchPlan | null;
  adding: DockTarget | null;
  full: boolean;
};

/**
 * DockProvider holds the floating player. It sits above the page routes, so
 * streams keep playing while you move between pages. It plays one tile, or
 * up to four in multiview; only the focused tile has sound. Opening a
 * channel replaces the focused tile, closing stops everything (the players
 * unmount and the server releases the connections).
 *
 * Before anything new opens, the server is asked (POST /watch/plan) whether
 * it fits the provider connection limits and the user's stream limit. A
 * tile someone already watches reuses that connection; one that would go
 * over a limit is held back with a warning and a way to make room.
 */
export function DockProvider({ children }: { children: ReactNode }) {
  const [state, setStateRaw] = useState<DockState>(emptyDock);
  const stateRef = useRef(state);
  const setState = useCallback((s: DockState) => {
    stateRef.current = s;
    setStateRaw(s);
  }, []);
  const [mode, setMode] = useState<DockMode>(savedSize);
  const [pos, setPos] = useState<Point | null>(null);
  const [pending, setPending] = useState<Pending | null>(null);
  const plan = usePlanWatch();
  const planRef = useRef(plan.mutateAsync);
  useEffect(() => {
    planRef.current = plan.mutateAsync;
  });

  const show = useCallback(() => setMode((m) => (m === "tab" ? savedSize() : m)), []);

  /** request applies a change once the server says it fits. */
  const request = useCallback(
    (next: DockState, adding: DockTarget | null) => {
      const cur = stateRef.current;
      const ch = changeOf(cur.tiles, next.tiles);
      // Nothing new opens, or nothing plays yet: the player itself explains
      // a refused stream, so there is nothing to warn about first.
      if (!ch.opens || cur.tiles.length === 0) {
        setPending(null);
        setState(next);
        return;
      }
      void planRef.current({ tiles: ch.tiles, drop: ch.drop }).then(
        (p) => {
          if (stateRef.current !== cur) return; // something else changed meanwhile
          if (p.fits) {
            setPending(null);
            setState(next);
          } else {
            setPending({ cur, next, plan: p, adding, full: false });
            show();
          }
        },
        // An older server or a network blip: let the player try.
        () => setState(next),
      );
    },
    [setState, show],
  );

  const open = useCallback(
    (t: DockTarget) => {
      const cur = stateRef.current;
      request(replaceTile(cur, cur.focus, t), t);
      show();
    },
    [request, show],
  );
  const add = useCallback(
    (t: DockTarget) => {
      const cur = stateRef.current;
      show();
      if (cur.tiles.length >= MAX_TILES && !cur.tiles.some((x) => sameTarget(x, t))) {
        setPending({ cur, next: cur, plan: null, adding: t, full: true });
        return;
      }
      request(addTile(cur, t), t);
    },
    [request, show],
  );
  const replace = useCallback((i: number, t: DockTarget) => request(replaceTile(stateRef.current, i, t), t), [request]);
  const remove = useCallback((i: number) => setState(removeTile(stateRef.current, i)), [setState]);
  const setFocus = useCallback((i: number) => setState({ ...stateRef.current, focus: i }), [setState]);
  const setLayout = useCallback((l: Layout) => setState({ ...stateRef.current, layout: l }), [setState]);
  const close = useCallback(() => {
    setPending(null);
    setState(emptyDock);
  }, [setState]);

  const dock = useMemo<Dock>(
    () => ({
      target: state.tiles[state.focus] ?? null,
      tiles: state.tiles,
      focus: state.focus,
      layout: state.layout,
      open,
      add,
      replace,
      remove,
      setFocus,
      setLayout,
      close,
    }),
    [state, open, add, replace, remove, setFocus, setLayout, close],
  );

  const changeMode = (m: DockMode) => {
    if (m !== "tab") {
      try {
        localStorage.setItem(SIZE_KEY, m);
      } catch {
        // private mode: size just isn't remembered
      }
    }
    setMode(m);
  };

  return (
    <DockContext value={dock}>
      {children}
      {state.tiles.length > 0 && (
        <PlayerDock
          dock={dock}
          mode={mode}
          onMode={changeMode}
          pos={pos}
          onPos={setPos}
          pending={pending}
          onResolve={(next) => {
            setPending(null);
            if (next) setState(next);
          }}
        />
      )}
    </DockContext>
  );
}

/** useTargetTitle names what a tile plays: its given title, else the channel's name. */
function useTargetTitle(t: DockTarget): string {
  const channel = useChannel(t.kind === "channel" ? t.id : null);
  if (t.title) return t.title;
  const c = channel.data;
  if (c) return `${c.number != null ? `${c.number} · ` : ""}${c.name}`;
  return t.kind === "stream" ? "Event feed" : "Loading…";
}

function TargetName({ t }: { t: DockTarget }) {
  return <>{useTargetTitle(t)}</>;
}

type Overlay = { kind: "switch"; tile: number } | { kind: "add" } | null;

function PlayerDock({
  dock,
  mode,
  onMode,
  pos,
  onPos,
  pending,
  onResolve,
}: {
  dock: Dock;
  mode: DockMode;
  onMode: (m: DockMode) => void;
  pos: Point | null;
  onPos: (p: Point) => void;
  pending: Pending | null;
  onResolve: (next: DockState | null) => void;
}) {
  const { tiles, focus, layout } = dock;
  const target = tiles[focus] ?? tiles[0]!;
  const multi = tiles.length > 1;
  const focusedTitle = useTargetTitle(target);
  const title = multi ? `Multiview · ${focusedTitle}` : focusedTitle;
  const out = useMyOutputs();
  const { live } = useLiveNow();

  const winRef = useRef<HTMLDivElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const drag = useRef<{ dx: number; dy: number } | null>(null);
  const [vw, setVw] = useState(() => window.innerWidth);
  const [vh, setVh] = useState(() => window.innerHeight);
  const [fullscreen, setFullscreen] = useState(false);
  const [overlay, setOverlay] = useState<Overlay>(null);
  const width = multi
    ? multiviewWidth(mode === "small" ? "small" : "large", layout, tiles.length, vw, vh)
    : dockWidth(mode === "small" ? "small" : "large", vw);

  // The connection meter: what the tiles playing now hold, per provider.
  const held = useMemo<WatchPlanRequest>(
    () => ({
      tiles: tiles.map((t) => ({ kind: t.kind, id: t.id, held: true })),
    }),
    [tiles],
  );
  const conns = useConnections(held, multi && mode !== "tab");
  const limited = (conns.data?.providers ?? []).filter((p) => p.limit > 0);

  // Keep the window on screen when the browser or the window size changes.
  const reclamp = useCallback(() => {
    const el = winRef.current;
    if (!el || !pos) return;
    const r = el.getBoundingClientRect();
    const next = clampPosition(pos, r.width, r.height, window.innerWidth, window.innerHeight);
    if (next.x !== pos.x || next.y !== pos.y) onPos(next);
  }, [pos, onPos]);
  useLayoutEffect(reclamp, [reclamp, width, mode, overlay, pending]);
  useEffect(() => {
    const onResize = () => {
      setVw(window.innerWidth);
      setVh(window.innerHeight);
      reclamp();
    };
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, [reclamp]);

  useEffect(() => {
    const onChange = () => setFullscreen(document.fullscreenElement === bodyRef.current && !!bodyRef.current);
    document.addEventListener("fullscreenchange", onChange);
    return () => document.removeEventListener("fullscreenchange", onChange);
  }, []);

  // A tile that went away can't stay the one being switched.
  const overlayNow: Overlay = overlay?.kind === "switch" && overlay.tile >= tiles.length ? null : overlay;

  const toggleFullscreen = () => {
    if (document.fullscreenElement) void document.exitFullscreen().catch(() => undefined);
    else void bodyRef.current?.requestFullscreen().catch(() => undefined);
  };

  const onPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || (e.target as HTMLElement).closest("button,a,select,input")) return;
    const r = winRef.current?.getBoundingClientRect();
    if (!r) return;
    drag.current = { dx: e.clientX - r.left, dy: e.clientY - r.top };
    e.currentTarget.setPointerCapture(e.pointerId);
    e.preventDefault();
  };
  const onPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    const r = winRef.current?.getBoundingClientRect();
    if (!d || !r) return;
    onPos(clampPosition({ x: e.clientX - d.dx, y: e.clientY - d.dy }, r.width, r.height, window.innerWidth, window.innerHeight));
  };
  const endDrag = () => {
    drag.current = null;
  };

  const step = (dir: 1 | -1) => {
    const e = stepLive(live, target, dir);
    const t = e && watchTargetOf(e);
    if (t) dock.replace(focus, t);
  };

  const placement = pos ? { left: pos.x, top: pos.y } : { right: 24, bottom: "calc(24px + env(safe-area-inset-bottom))" };
  const iconBtn = "inline-flex rounded-lg p-1.5 text-muted transition-colors hover:bg-panel-hover hover:text-strong";
  const placeholders = layout === "2x2" || layout === "1+3" ? MAX_TILES - tiles.length : 0;
  const gridCols = {
    single: "grid-cols-1",
    "2up": "grid-cols-2",
    "1+3": "grid-cols-3",
    "2x2": "grid-cols-2",
  }[layout];
  const gridStyle = {
    "--rw-fs-width": `calc((100vh - 16px) / ${layoutRatio(layout, tiles.length)})`,
  } as CSSProperties;
  const showOverlay = overlayNow !== null || pending !== null;

  return (
    <>
      <div
        ref={winRef}
        role="dialog"
        aria-label={`Player: ${title}`}
        style={{ ...placement, width }}
        className={`rw-pop fixed z-50 overflow-hidden rounded-2xl border border-[#2a2a30] bg-[#0c0c0e] shadow-2xl shadow-black/80 ring-1 ring-accent/25 ${
          mode === "tab" ? "hidden" : ""
        }`}
      >
        <div
          className="flex cursor-grab touch-none select-none items-center gap-1 border-b border-border bg-[#141417] py-2 pr-2 pl-3 active:cursor-grabbing"
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={endDrag}
          onPointerCancel={endDrag}
          onDoubleClick={(e) => {
            if (!(e.target as HTMLElement).closest("button,a")) onMode(mode === "small" ? "large" : "small");
          }}
          title="Drag to move · double-click to resize"
        >
          <LiveBadge />
          <span className="ml-1 min-w-0 flex-1 truncate text-sm font-semibold text-strong">{title}</span>
          {multi && limited.length > 0 && (
            <span className="mr-1 hidden shrink-0 gap-1.5 text-xs text-muted sm:flex" title="Provider connections in use (everyone's) / allowed">
              {limited.map((p) => (
                <span
                  key={p.id}
                  className={`rounded px-1.5 py-0.5 tabular-nums ${p.in_use >= p.limit ? "bg-accent-soft text-accent-fg" : "bg-panel-hover"}`}
                >
                  {p.name} {p.in_use}/{p.limit}
                </span>
              ))}
            </span>
          )}
          {multi && (
            <span className="mr-1 hidden shrink-0 rounded-lg border border-border p-0.5 md:flex" role="group" aria-label="Layout">
              {layoutsFor(tiles.length).map((l) => (
                <button
                  key={l}
                  type="button"
                  onClick={() => dock.setLayout(l)}
                  className={`rounded-md px-2 py-0.5 text-xs ${l === layout ? "bg-accent text-white" : "text-muted hover:text-strong"}`}
                  aria-pressed={l === layout}
                >
                  {layoutLabel(l)}
                </button>
              ))}
            </span>
          )}
          <button
            type="button"
            className={iconBtn}
            onClick={() => step(-1)}
            disabled={live.length === 0}
            title="Previous live game"
            aria-label="Previous live game"
          >
            <PrevIcon />
          </button>
          <button
            type="button"
            className={iconBtn}
            onClick={() => step(1)}
            disabled={live.length === 0}
            title="Next live game"
            aria-label="Next live game"
          >
            <NextIcon />
          </button>
          <CastButtons target={target} title={focusedTitle} className={iconBtn} />
          <button
            type="button"
            className={iconBtn}
            onClick={() => setOverlay(overlayNow?.kind === "switch" ? null : { kind: "switch", tile: focus })}
            title={multi ? "Switch the tile with sound: other feeds, live games, channels" : "Switch channel or feed"}
            aria-label="Switch channel or feed"
          >
            <SwitchIcon />
          </button>
          {tiles.length < MAX_TILES && (
            <button
              type="button"
              className={iconBtn}
              onClick={() => setOverlay(overlayNow?.kind === "add" ? null : { kind: "add" })}
              title="Add a game to multiview"
              aria-label="Add to multiview"
            >
              {multi ? <PlusIcon /> : <GridIcon />}
            </button>
          )}
          {!multi && (
            <a
              href={watchPath(target)}
              target="_blank"
              rel="noopener"
              onClick={dock.close}
              className={iconBtn}
              title="Open in a new tab"
              aria-label="Open in a new tab"
            >
              <PopOutIcon />
            </a>
          )}
          <button type="button" className={iconBtn} onClick={() => onMode("tab")} title="Minimise to the bottom bar" aria-label="Minimise">
            <MinimizeIcon />
          </button>
          <button
            type="button"
            className={iconBtn}
            onClick={() => onMode(mode === "small" ? "large" : "small")}
            title={mode === "small" ? "Larger" : "Smaller"}
            aria-label={mode === "small" ? "Larger" : "Smaller"}
          >
            {mode === "small" ? <GrowIcon /> : <ShrinkIcon />}
          </button>
          <button type="button" className={iconBtn} onClick={toggleFullscreen} title="Fullscreen" aria-label="Fullscreen">
            <FullscreenIcon />
          </button>
          <button
            type="button"
            onClick={dock.close}
            className="ml-0.5 inline-flex rounded-lg bg-accent p-1.5 text-white transition-colors hover:bg-accent-hover"
            title={multi ? "Close and stop every stream" : "Close and stop the stream"}
            aria-label="Close player and stop the stream"
          >
            <CloseIcon />
          </button>
        </div>
        <div ref={bodyRef} className={`rw-player-body relative p-2 ${showOverlay && !fullscreen ? "min-h-[460px]" : ""}`}>
          <div className={`rw-grid grid gap-1.5 ${gridCols} ${multi ? "rw-grid-multi" : "rw-grid-single"}`} style={gridStyle}>
            {tiles.map((t, i) => (
              <Tile
                key={tileKey(t)}
                target={t}
                index={i}
                focused={i === focus}
                multi={multi}
                slot={tileSlot(layout, i, focus)}
                externalHref={t.kind === "channel" && out.data ? playLinks(out.data.stream_url_template, t.id).playlist : undefined}
                onFocus={() => dock.setFocus(i)}
                onSwitch={() => setOverlay({ kind: "switch", tile: i })}
                onRemove={() => dock.remove(i)}
              />
            ))}
            {Array.from({ length: placeholders }, (_, i) => (
              <button
                key={`empty-${i}`}
                type="button"
                onClick={() => setOverlay({ kind: "add" })}
                style={{ order: 10 + i }}
                className="flex aspect-video items-center justify-center gap-1.5 rounded-md border border-dashed border-border text-xs text-muted transition-colors hover:border-accent-line hover:text-strong"
              >
                <PlusIcon size={14} /> Add a game
              </button>
            ))}
          </div>
          {showOverlay && (
            <div className="absolute inset-0 z-10 flex justify-center bg-black/70 p-3">
              <div className="flex h-full w-full max-w-xl flex-col">
                {pending ? (
                  <LimitWarning pending={pending} onResolve={onResolve} />
                ) : overlayNow?.kind === "switch" ? (
                  <ChannelSwitcher
                    heading={multi ? `Switch tile ${overlayNow.tile + 1}` : "Switch channel or feed"}
                    current={tiles[overlayNow.tile] ?? null}
                    playing={tiles}
                    onClose={() => setOverlay(null)}
                    onPick={(t) => {
                      setOverlay(null);
                      dock.replace(overlayNow.tile, t);
                    }}
                  />
                ) : (
                  <ChannelSwitcher
                    heading="Add to multiview"
                    current={null}
                    playing={tiles}
                    onClose={() => setOverlay(null)}
                    onPick={(t) => {
                      setOverlay(null);
                      dock.add(t);
                    }}
                  />
                )}
              </div>
            </div>
          )}
          {fullscreen && (
            <button
              type="button"
              onClick={toggleFullscreen}
              className="absolute top-4 right-4 z-20 inline-flex rounded-lg bg-black/60 p-2 text-white opacity-60 transition-opacity hover:opacity-100"
              title="Exit fullscreen"
              aria-label="Exit fullscreen"
            >
              <ExitFullscreenIcon size={20} />
            </button>
          )}
        </div>
      </div>

      {mode === "tab" && (
        <div className="rw-pop fixed bottom-[calc(1rem+env(safe-area-inset-bottom))] left-1/2 z-50 flex max-w-[92vw] -translate-x-1/2 items-center gap-2 rounded-full border border-[#2a2a30] bg-[#141417] py-1.5 pr-1.5 pl-3 shadow-2xl shadow-black/80 ring-1 ring-accent/25">
          <LiveBadge />
          <button
            type="button"
            onClick={() => onMode(savedSize())}
            className="min-w-0 max-w-[50vw] truncate text-sm font-semibold text-strong hover:text-accent-fg"
            title="Show the player"
          >
            {title}
          </button>
          <button type="button" className={iconBtn} onClick={() => onMode(savedSize())} title="Show the player" aria-label="Show the player">
            <RestoreIcon />
          </button>
          <button
            type="button"
            onClick={dock.close}
            className="inline-flex rounded-full bg-accent p-1.5 text-white transition-colors hover:bg-accent-hover"
            title="Close and stop the stream"
            aria-label="Close player and stop the stream"
          >
            <CloseIcon />
          </button>
        </div>
      )}
    </>
  );
}

/** Tile is one player in the grid. Clicking it gives it the sound. */
function Tile({
  target,
  index,
  focused,
  multi,
  slot,
  externalHref,
  onFocus,
  onSwitch,
  onRemove,
}: {
  target: DockTarget;
  index: number;
  focused: boolean;
  multi: boolean;
  slot: { span: 1 | 2 | 3; order: number };
  externalHref?: string;
  onFocus: () => void;
  onSwitch: () => void;
  onRemove: () => void;
}) {
  const title = useTargetTitle(target);
  const span = { 1: "col-span-1", 2: "col-span-2", 3: "col-span-3" }[slot.span];
  const player = (
    <LivePlayer
      channelId={target.kind === "channel" ? target.id : 0}
      streamId={target.kind === "stream" ? target.id : undefined}
      externalHref={externalHref}
      audio={focused}
      compact={multi}
    />
  );
  return (
    <div
      style={{ order: slot.order }}
      className={`group relative min-w-0 ${span} ${multi ? `overflow-hidden rounded-md ring-2 ${focused ? "ring-accent" : "ring-transparent hover:ring-border"}` : ""}`}
      onPointerDownCapture={(e) => {
        // A click anywhere on another tile gives it the sound; the tile's
        // own buttons still work.
        if (multi && !focused && !(e.target as HTMLElement).closest("button,a,select")) onFocus();
      }}
    >
      <CastView target={target} compact={multi}>
        {player}
      </CastView>
      {multi && (
        <div className="pointer-events-none absolute inset-x-0 top-0 flex items-center gap-1 bg-gradient-to-b from-black/80 to-transparent px-2 pt-1.5 pb-4 text-xs opacity-0 transition-opacity group-hover:opacity-100 has-[:focus-visible]:opacity-100">
          <span className="pointer-events-auto rounded bg-black/50 px-1 text-[10px] tabular-nums text-muted">{index + 1}</span>
          <span className="min-w-0 flex-1 truncate font-semibold text-white">{title}</span>
          {focused ? (
            <span
              className="inline-flex items-center gap-1 rounded bg-accent px-1.5 py-0.5 text-[10px] font-semibold text-white"
              title="This tile has the sound"
            >
              <SoundIcon size={11} /> Sound
            </span>
          ) : (
            <button
              type="button"
              onClick={onFocus}
              className="pointer-events-auto inline-flex items-center gap-1 rounded bg-black/60 px-1.5 py-0.5 text-[10px] text-white hover:bg-accent"
              title="Play this tile's sound"
            >
              <SoundIcon size={11} /> Listen
            </button>
          )}
          <button
            type="button"
            onClick={onSwitch}
            className="pointer-events-auto inline-flex rounded bg-black/60 p-1 text-white hover:bg-accent"
            title="Switch this tile"
            aria-label={`Switch tile ${index + 1}`}
          >
            <SwitchIcon size={12} />
          </button>
          <button
            type="button"
            onClick={onRemove}
            className="pointer-events-auto inline-flex rounded bg-black/60 p-1 text-white hover:bg-accent"
            title="Close this tile and stop its stream"
            aria-label={`Close tile ${index + 1}`}
          >
            <CloseIcon size={12} />
          </button>
        </div>
      )}
      {multi && focused && (
        <span
          className="pointer-events-none absolute bottom-1.5 left-1.5 inline-flex rounded bg-accent/90 p-1 text-white group-hover:hidden"
          title="This tile has the sound"
        >
          <SoundIcon size={12} />
        </span>
      )}
    </div>
  );
}

/** candidates are the ways to make room for a change that doesn't fit: drop
 * one of the tiles playing now (or, when multiview is full, play the new
 * game in its place). */
function candidates(p: Pending): { stop: DockTarget; next: DockState }[] {
  if (p.full && p.adding) {
    const adding = p.adding;
    return p.cur.tiles.map((t, i) => ({
      stop: t,
      next: replaceTile(p.cur, i, adding),
    }));
  }
  return p.cur.tiles
    .filter((t) => p.next.tiles.some((n) => sameTarget(n, t)))
    .map((t) => ({
      stop: t,
      next: removeTile(
        p.next,
        p.next.tiles.findIndex((n) => sameTarget(n, t)),
      ),
    }))
    .filter((c) => c.next.tiles.length > 0);
}

/** LimitWarning explains why a change was held back (a provider's
 * connection limit, the user's stream limit, a full multiview) and offers
 * the changes that would fit. */
function LimitWarning({ pending, onResolve }: { pending: Pending; onResolve: (next: DockState | null) => void }) {
  const options = useMemo(() => candidates(pending), [pending]);
  const bodies = useMemo(
    () =>
      options.map((o) => {
        const ch = changeOf(pending.cur.tiles, o.next.tiles);
        return { tiles: ch.tiles, drop: ch.drop };
      }),
    [options, pending.cur.tiles],
  );
  const checks = useWatchPlans(bodies);
  const p = pending.plan;
  const reasons: ReactNode[] = [];
  if (pending.full) reasons.push("Multiview already plays four tiles. Pick one to replace.");
  if (p) {
    for (const t of p.tiles) {
      if (t.status === "unavailable") reasons.push(`${t.name || "This channel"} has no working streams right now.`);
      if (t.status !== "blocked") continue;
      const prov = p.providers.find((x) => x.id === t.provider_id);
      reasons.push(
        prov
          ? `${t.name} needs a new connection to ${prov.name}, which allows ${prov.limit} at once. ${
              prov.in_use >= prov.limit ? `${prov.in_use === 1 ? "It is" : `All ${prov.in_use} are`} in use: ${prov.channels.join(", ")}.` : ""
            }`
          : `${t.name} has no provider with a free connection.`,
      );
    }
    if (p.user_limit > 0 && p.user_streams > p.user_limit) {
      reasons.push(`Your account allows ${p.user_limit} stream${p.user_limit === 1 ? "" : "s"} at once; this would make ${p.user_streams}.`);
    }
  }
  const shared = p?.tiles.filter((t) => t.status === "shared") ?? [];
  const ready = options.map((o, i) => ({
    ...o,
    plan: checks[i]?.data,
    loading: checks[i]?.isLoading ?? true,
  }));
  const fitting = ready.filter((o) => o.plan?.fits);
  const loading = ready.some((o) => o.loading);

  return (
    <div
      className="flex max-h-full flex-col overflow-hidden rounded-xl border border-accent-line bg-panel shadow-2xl shadow-black/80"
      role="alertdialog"
      aria-label="Not enough connections"
    >
      <div className="border-b border-border px-4 py-2.5">
        <h3 className="font-display text-base font-bold text-strong">{pending.full ? "Multiview is full" : "Not enough connections"}</h3>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-3 text-sm">
        {pending.adding && (
          <p>
            You asked to play{" "}
            <span className="font-semibold text-strong">
              <TargetName t={pending.adding} />
            </span>
            .
          </p>
        )}
        {reasons.map((r, i) => (
          <p key={i} className="rounded-lg border border-warn/40 bg-warn/10 px-3 py-2">
            {r}
          </p>
        ))}
        {shared.length > 0 && (
          <p className="text-xs text-muted">
            {shared.map((t) => t.name).join(", ")} would share a connection that is already open, so {shared.length === 1 ? "it costs" : "they cost"}{" "}
            nothing extra.
          </p>
        )}
        {options.length > 0 && (
          <div className="flex flex-col gap-1.5">
            <p className="text-xs font-medium uppercase tracking-wide text-muted">Make room</p>
            {loading && fitting.length === 0 && <p className="text-muted">Checking which tile to stop…</p>}
            {fitting.map((o) => (
              <button
                key={tileKey(o.stop)}
                type="button"
                onClick={() => onResolve(o.next)}
                className="flex items-center gap-2 rounded-lg border border-border bg-field px-3 py-2 text-left transition-colors hover:border-accent-line"
              >
                <CloseIcon size={14} />
                <span className="min-w-0 flex-1 truncate">
                  {pending.full ? "Replace " : "Stop "}
                  <span className="font-semibold text-strong">
                    <TargetName t={o.stop} />
                  </span>
                  {!pending.full && " to make room"}
                </span>
              </button>
            ))}
            {!loading && fitting.length === 0 && (
              <p className="text-muted">Stopping one of your tiles wouldn&apos;t free enough: the connections are used by other people or apps.</p>
            )}
          </div>
        )}
      </div>
      <div className="flex justify-end gap-2 border-t border-border px-4 py-2.5">
        {!pending.full && (
          <Button onClick={() => onResolve(pending.next)} title="The server refuses it if nothing has freed up meanwhile">
            Try anyway
          </Button>
        )}
        <Button variant="primary" onClick={() => onResolve(null)}>
          Keep what&apos;s playing
        </Button>
      </div>
    </div>
  );
}
