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
  fitWidth,
  resizeBox,
  type Box,
  type ResizeEdge,
  emptyDock,
  layoutLabel,
  layoutRatio,
  layoutsFor,
  MAX_TILES,
  multiviewWidth,
  pageWidth,
  PHONE,
  PHONE_LANDSCAPE,
  phoneGrid,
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
import { isStandalone } from "../lib/push";
import { useMedia } from "../lib/useWide";
import { stepLive, watchTargetOf } from "../lib/sports";
import { useLiveNow } from "../lib/sportsHooks";
import { CastButtons, CastView } from "./Cast";
import { ChannelSwitcher } from "./ChannelSwitcher";
import {
  ChevronIcon,
  CloseIcon,
  ExitFullscreenIcon,
  FullscreenIcon,
  GridIcon,
  GrowIcon,
  MinimizeIcon,
  MoreIcon,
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

const WIDTH_KEY = "riskwatch.player.width";

type Widths = { single: number | null; multi: number | null };

/** savedWidths are the widths the user last dragged the window to. */
function savedWidths(): Widths {
  try {
    const v = JSON.parse(localStorage.getItem(WIDTH_KEY) ?? "null") as Partial<Widths> | null;
    const num = (x: unknown) => (typeof x === "number" && x > 0 ? x : null);
    return { single: num(v?.single), multi: num(v?.multi) };
  } catch {
    return { single: null, multi: null };
  }
}

function saveWidths(w: Widths) {
  try {
    localStorage.setItem(WIDTH_KEY, JSON.stringify(w));
  } catch {
    // private mode: the size just isn't remembered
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
  const [vw, setVw] = useState(pageWidth);
  const [vh, setVh] = useState(() => window.innerHeight);
  const [fullscreen, setFullscreen] = useState(false);
  const [overlay, setOverlay] = useState<Overlay>(null);
  // The window's width: the one the user dragged it to (one for a single
  // picture, one for multiview), else the default for the mode. The height
  // follows the picture's 16:9 shape.
  const ratio = layoutRatio(multi ? layout : "single", tiles.length);
  const [chosen, setChosen] = useState<{ single: number | null; multi: number | null }>(savedWidths);
  const [resizing, setResizing] = useState<Box | null>(null);
  const want = chosen[multi ? "multi" : "single"];
  const width = resizing
    ? resizing.w
    : want != null
      ? fitWidth(want, ratio, vw, vh)
      : multi
        ? multiviewWidth(mode === "small" ? "small" : "large", layout, tiles.length, vw, vh)
        : dockWidth(mode === "small" ? "small" : "large", vw);
  // Maximised: the player fills the browser window (not the monitor).
  const [maxed, setMaxed] = useState(false);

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
      setVw(pageWidth());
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

  // Phones get a full-screen sheet (mode large/small) or a mini bar (tab)
  // instead of the floating window. Same players either way, so switching
  // never reconnects a stream.
  const phone = useMedia(PHONE);
  const landscape = useMedia(PHONE_LANDSCAPE);
  const sheet = phone && mode !== "tab";
  const mini = phone && mode === "tab";
  const [more, setMore] = useState(false);
  usePhoneSheet(sheet, mini, () => onMode("tab"));

  const toggleFullscreen = () => {
    if (document.fullscreenElement) {
      void document.exitFullscreen().catch(() => undefined);
      return;
    }
    const body = bodyRef.current;
    if (!body) return;
    if (document.fullscreenEnabled && body.requestFullscreen) {
      void body
        .requestFullscreen()
        // Phones: turn the picture sideways (Android allows it in fullscreen).
        .then(() => (phone ? lockLandscape() : undefined))
        .catch(() => undefined);
      return;
    }
    // iPhone Safari can only put a <video> itself in fullscreen.
    const video: (HTMLVideoElement & { webkitEnterFullscreen?: () => void }) | null =
      body.querySelector("[data-focus] video") ?? body.querySelector("video");
    video?.webkitEnterFullscreen?.();
  };

  const onPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (maxed || e.button !== 0 || (e.target as HTMLElement).closest("button,a,select,input")) return;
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

  // Resizing from an edge or corner. The window's box at the start and the
  // pointer's start point are kept; every move recomputes from them.
  const sizing = useRef<{ edge: ResizeEdge; start: Box; px: number; py: number } | null>(null);
  const onResizeDown = (edge: ResizeEdge) => (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const r = winRef.current?.getBoundingClientRect();
    if (!r) return;
    const start = { x: r.left, y: r.top, w: r.width, h: r.height };
    sizing.current = { edge, start, px: e.clientX, py: e.clientY };
    setResizing(start);
    onPos({ x: r.left, y: r.top });
    e.currentTarget.setPointerCapture(e.pointerId);
    e.preventDefault();
    e.stopPropagation();
  };
  const onResizeMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const z = sizing.current;
    if (!z) return;
    const b = resizeBox(z.edge, z.start, e.clientX - z.px, e.clientY - z.py, ratio, pageWidth(), window.innerHeight);
    setResizing(b);
    onPos({ x: b.x, y: b.y });
  };
  const endResize = () => {
    const z = sizing.current;
    sizing.current = null;
    if (!z || !resizing) return;
    const next = { ...chosen, [multi ? "multi" : "single"]: resizing.w };
    setChosen(next);
    saveWidths(next);
    setResizing(null);
  };
  const resetSize = () => {
    const next = { ...chosen, [multi ? "multi" : "single"]: null };
    setChosen(next);
    saveWidths(next);
  };

  // Esc leaves the maximised player (unless a menu over it is open or the
  // browser's own fullscreen takes Esc). The page behind doesn't scroll.
  useEffect(() => {
    if (!maxed || mode === "tab" || phone) return;
    const root = document.documentElement;
    root.classList.add("rw-max-open");
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !document.fullscreenElement && !winRef.current?.querySelector(".rw-overlay")) setMaxed(false);
    };
    window.addEventListener("keydown", onKey);
    return () => {
      root.classList.remove("rw-max-open");
      window.removeEventListener("keydown", onKey);
    };
  }, [maxed, mode, phone]);

  const step = (dir: 1 | -1) => {
    const e = stepLive(live, target, dir);
    const t = e && watchTargetOf(e);
    if (t) dock.replace(focus, t);
  };

  const placement = pos ? { left: pos.x, top: pos.y } : { right: 24, bottom: "calc(24px + env(safe-area-inset-bottom))" };
  const iconBtn = "inline-flex rounded-lg p-1.5 text-muted transition-colors hover:bg-panel-hover hover:text-strong";
  const bigIcon = "inline-flex rounded-full p-2 text-muted active:bg-panel-hover";
  const pill =
    "inline-flex items-center gap-1.5 rounded-full border border-border bg-panel px-3.5 py-2 text-sm font-medium text-strong active:bg-panel-hover disabled:opacity-40";
  const pillIcon = "inline-flex items-center rounded-full border border-border bg-panel p-2.5 text-strong active:bg-panel-hover";
  const placeholders = phone ? (mini ? 0 : phoneGrid(tiles.length).placeholders) : layout === "2x2" || layout === "1+3" ? MAX_TILES - tiles.length : 0;
  const gridCols = {
    single: "grid-cols-1",
    "2up": "grid-cols-2",
    "1+3": "grid-cols-3",
    "2x2": "grid-cols-2",
  }[layout];
  const gridStyle = {
    "--rw-fs-width": `calc((100vh - 16px) / ${layoutRatio(layout, tiles.length)})`,
    "--rw-max-width": `calc((100vh - 64px) / ${layoutRatio(layout, tiles.length)})`,
  } as CSSProperties;
  const max = maxed && !phone;
  const showOverlay = (overlayNow !== null || pending !== null) && !mini;
  // A phone turned sideways shows only the picture.
  const fill = sheet && landscape && !showOverlay;
  const pgrid = phoneGrid(tiles.length);
  const expand = () => onMode(savedSize());

  return (
    <>
      <div
        ref={winRef}
        role="dialog"
        aria-label={`Player: ${title}`}
        style={phone || max ? undefined : { ...placement, width }}
        className={
          sheet
            ? "rw-sheet rw-pop fixed inset-0 z-50 flex flex-col overflow-y-auto overscroll-contain bg-deep"
            : mini
              ? "rw-mini rw-pop fixed inset-x-2 bottom-[calc(0.5rem+env(safe-area-inset-bottom))] z-50 flex flex-row-reverse items-center overflow-hidden rounded-xl border border-edge bg-chrome shadow-2xl shadow-black/80 ring-1 ring-accent/25"
              : max
                ? `fixed inset-0 z-50 flex flex-col overflow-hidden bg-deep ${mode === "tab" ? "hidden" : ""}`
                : `rw-pop fixed z-50 rounded-2xl border border-edge bg-deep shadow-2xl shadow-black/80 ring-1 ring-accent/25 ${
                    mode === "tab" ? "hidden" : ""
                  } ${resizing ? "select-none" : ""}`
        }
      >
        {sheet && (
          <div className={`flex items-center gap-2 border-b border-border bg-chrome py-2 pr-2 pl-1 ${fill ? "hidden" : ""}`}>
            <button type="button" className={bigIcon} onClick={() => onMode("tab")} title="Minimise" aria-label="Minimise">
              <ChevronIcon size={22} />
            </button>
            <LiveBadge />
            <span className="min-w-0 flex-1 truncate font-semibold text-strong">{title}</span>
            <button
              type="button"
              onClick={dock.close}
              className="inline-flex rounded-full bg-accent p-2 text-on-accent"
              title="Close and stop the stream"
              aria-label="Close player and stop the stream"
            >
              <CloseIcon size={18} />
            </button>
          </div>
        )}
        {mini && (
          <div className="flex min-w-0 flex-1 items-center gap-1 py-1 pr-1.5 pl-3">
            <button type="button" onClick={expand} className="flex min-w-0 flex-1 flex-col items-start text-left" title="Open the player">
              <LiveBadge />
              <span className="mt-0.5 w-full truncate text-sm font-semibold text-strong">{focusedTitle}</span>
            </button>
            <button type="button" className={bigIcon} onClick={expand} title="Open the player" aria-label="Show the player">
              <RestoreIcon size={20} />
            </button>
            <button
              type="button"
              onClick={dock.close}
              className="inline-flex rounded-full bg-accent p-2 text-on-accent"
              title="Close and stop the stream"
              aria-label="Close player and stop the stream"
            >
              <CloseIcon size={16} />
            </button>
          </div>
        )}
        {!phone && (
        <div
          className={`flex touch-none select-none items-center gap-1 border-b border-border bg-chrome py-2 pr-2 pl-3 ${
            max ? "" : "cursor-grab rounded-t-2xl active:cursor-grabbing"
          }`}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={endDrag}
          onPointerCancel={endDrag}
          onDoubleClick={(e) => {
            if (!(e.target as HTMLElement).closest("button,a")) setMaxed(!maxed);
          }}
          title={max ? "Double-click to go back to the floating window" : "Drag to move · drag an edge or corner to resize · double-click to fill the browser window"}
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
                  className={`rounded-md px-2 py-0.5 text-xs ${l === layout ? "bg-accent text-on-accent" : "text-muted hover:text-strong"}`}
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
            onClick={() => setMaxed(!maxed)}
            title={max ? "Back to the floating window (Esc)" : "Fill the browser window"}
            aria-label={max ? "Back to the floating window" : "Fill the browser window"}
            aria-pressed={max}
          >
            {max ? <ShrinkIcon /> : <GrowIcon />}
          </button>
          <button type="button" className={iconBtn} onClick={toggleFullscreen} title="Full screen (whole monitor)" aria-label="Full screen">
            <FullscreenIcon />
          </button>
          <button
            type="button"
            onClick={dock.close}
            className="ml-0.5 inline-flex rounded-lg bg-accent p-1.5 text-on-accent transition-colors hover:bg-accent-hover"
            title={multi ? "Close and stop every stream" : "Close and stop the stream"}
            aria-label="Close player and stop the stream"
          >
            <CloseIcon />
          </button>
        </div>
        )}
        <div
          ref={bodyRef}
          onClick={mini ? expand : undefined}
          className={`rw-player-body ${
            sheet
              ? `${fill ? "rw-fill" : "p-2"}`
              : mini
                ? "w-36 shrink-0 cursor-pointer p-1.5"
                : max
                  ? "rw-max relative min-h-0 flex-1"
                  : `relative overflow-hidden rounded-b-2xl p-2 ${showOverlay && !fullscreen ? "min-h-[460px]" : ""}`
          }`}
        >
          <div
            className={`rw-grid grid gap-1.5 ${phone ? (mini || pgrid.cols === 1 ? "grid-cols-1" : "grid-cols-2") : gridCols} ${multi && !mini ? "rw-grid-multi" : "rw-grid-single"}`}
            style={gridStyle}
          >
            {tiles.map((t, i) => (
              <Tile
                key={tileKey(t)}
                target={t}
                index={i}
                focused={i === focus}
                multi={multi}
                slot={phone ? { span: 1, order: i } : tileSlot(layout, i, focus)}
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
            <div className={`rw-overlay absolute inset-0 z-10 flex justify-center p-3 ${sheet ? "bg-deep/95 pt-[calc(0.75rem+env(safe-area-inset-top))]" : "bg-black/70"}`}>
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
          {fill && !fullscreen && (
            <button
              type="button"
              onClick={() => onMode("tab")}
              className="absolute top-3 left-[calc(0.75rem+env(safe-area-inset-left))] z-20 inline-flex rounded-full bg-black/60 p-2 text-white opacity-70"
              title="Minimise"
              aria-label="Minimise"
            >
              <ChevronIcon size={20} />
            </button>
          )}
        </div>
        {sheet && !fill && (
          <div className="flex flex-col gap-2 px-3 pt-1 pb-[calc(1rem+env(safe-area-inset-bottom))]">
            <div className="flex flex-wrap gap-2">
              <button type="button" className={pill} onClick={() => setOverlay({ kind: "switch", tile: focus })}>
                <SwitchIcon size={16} /> Switch
              </button>
              {tiles.length < MAX_TILES && (
                <button type="button" className={pill} onClick={() => setOverlay({ kind: "add" })}>
                  {multi ? <PlusIcon size={16} /> : <GridIcon size={16} />} {multi ? "Add a game" : "Multiview"}
                </button>
              )}
              <button type="button" className={pill} onClick={toggleFullscreen}>
                <FullscreenIcon size={16} /> Full screen
              </button>
              <CastButtons target={target} title={focusedTitle} className={pillIcon} />
              <button type="button" className={pillIcon} onClick={() => setMore(!more)} aria-expanded={more} title="More" aria-label="More">
                <MoreIcon size={16} />
              </button>
            </div>
            {more && (
              <div className="flex flex-wrap gap-2">
                <button type="button" className={pill} onClick={() => step(-1)} disabled={live.length === 0}>
                  <PrevIcon size={16} /> Previous live game
                </button>
                <button type="button" className={pill} onClick={() => step(1)} disabled={live.length === 0}>
                  Next live game <NextIcon size={16} />
                </button>
                {!multi && !isStandalone() && (
                  <a href={watchPath(target)} target="_blank" rel="noopener" onClick={dock.close} className={pill}>
                    <PopOutIcon size={16} /> Open in a new tab
                  </a>
                )}
              </div>
            )}
            {multi && limited.length > 0 && (
              <p className="flex flex-wrap gap-1.5 text-xs text-muted">
                Connections in use:
                {limited.map((p) => (
                  <span key={p.id} className={`rounded px-1.5 tabular-nums ${p.in_use >= p.limit ? "bg-accent-soft text-accent-fg" : "bg-panel-hover"}`}>
                    {p.name} {p.in_use}/{p.limit}
                  </span>
                ))}
              </p>
            )}
            {multi && <p className="text-xs text-muted">Tap a tile to hear it.</p>}
          </div>
        )}
        {!phone && !max && mode !== "tab" && (
          <ResizeHandles onDown={onResizeDown} onMove={onResizeMove} onUp={endResize} onReset={resetSize} />
        )}
      </div>

      {mode === "tab" && !phone && (
        <div className="rw-pop fixed bottom-[calc(1rem+env(safe-area-inset-bottom))] left-1/2 z-50 flex max-w-[92vw] -translate-x-1/2 items-center gap-2 rounded-full border border-edge bg-chrome py-1.5 pr-1.5 pl-3 shadow-2xl shadow-black/80 ring-1 ring-accent/25">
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
            className="inline-flex rounded-full bg-accent p-1.5 text-on-accent transition-colors hover:bg-accent-hover"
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
      data-tile=""
      data-focus={focused ? "" : undefined}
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
        <div className="rw-tile-bar pointer-events-none absolute inset-x-0 top-0 flex items-center gap-1 bg-gradient-to-b from-black/80 to-transparent px-2 pt-1.5 pb-4 text-xs opacity-0 transition-opacity group-hover:opacity-100 has-[:focus-visible]:opacity-100">
          <span className="pointer-events-auto rounded bg-black/50 px-1 text-[10px] tabular-nums text-muted">{index + 1}</span>
          <span className="min-w-0 flex-1 truncate font-semibold text-white">{title}</span>
          {focused ? (
            <span
              className="inline-flex items-center gap-1 rounded bg-accent px-1.5 py-0.5 text-[10px] font-semibold text-on-accent"
              title="This tile has the sound"
            >
              <SoundIcon size={11} /> Sound
            </span>
          ) : (
            <button
              type="button"
              onClick={onFocus}
              className="pointer-events-auto inline-flex items-center gap-1 rounded bg-black/60 px-1.5 py-0.5 text-[10px] text-white hover:bg-accent hover:text-on-accent"
              title="Play this tile's sound"
            >
              <SoundIcon size={11} /> Listen
            </button>
          )}
          <button
            type="button"
            onClick={onSwitch}
            className="pointer-events-auto inline-flex rounded bg-black/60 p-1 text-white hover:bg-accent hover:text-on-accent"
            title="Switch this tile"
            aria-label={`Switch tile ${index + 1}`}
          >
            <SwitchIcon size={12} />
          </button>
          <button
            type="button"
            onClick={onRemove}
            className="pointer-events-auto inline-flex rounded bg-black/60 p-1 text-white hover:bg-accent hover:text-on-accent"
            title="Close this tile and stop its stream"
            aria-label={`Close tile ${index + 1}`}
          >
            <CloseIcon size={12} />
          </button>
        </div>
      )}
      {multi && focused && (
        <span
          className="rw-tile-bar pointer-events-none absolute bottom-1.5 left-1.5 inline-flex rounded bg-accent/90 p-1 text-on-accent group-hover:hidden"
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

/** lockLandscape turns a fullscreen player sideways where the browser allows it (Android). */
function lockLandscape() {
  const o = screen.orientation as ScreenOrientation & { lock?: (o: string) => Promise<void> };
  return o.lock?.("landscape").catch(() => undefined);
}

/**
 * usePhoneSheet: while the phone player sheet is open, the page behind it
 * doesn't scroll and the back button (or Android's back gesture) minimises
 * the player instead of leaving the page. The mini bar keeps room at the
 * bottom of the page so it never hides the last row.
 */
function usePhoneSheet(sheet: boolean, mini: boolean, onBack: () => void) {
  const backRef = useRef(onBack);
  useEffect(() => {
    backRef.current = onBack;
  });
  useEffect(() => {
    if (!sheet) return;
    sheetsOpen++;
    const root = document.documentElement;
    root.classList.add("rw-sheet-open");
    // Keep the router's own state (its index) so it sees the same page.
    if (!isSheetEntry(history.state)) history.pushState({ ...(history.state as object), rwPlayer: true }, "");
    const onPop = () => {
      if (!isSheetEntry(history.state)) backRef.current();
    };
    window.addEventListener("popstate", onPop);
    return () => {
      window.removeEventListener("popstate", onPop);
      sheetsOpen--;
      root.classList.remove("rw-sheet-open");
      // Closed or minimised with a button: drop the extra history entry.
      // Checked a moment later, so an effect that runs again at once (React's
      // strict mode) keeps it.
      queueMicrotask(() => {
        if (sheetsOpen === 0 && isSheetEntry(history.state)) history.back();
      });
    };
  }, [sheet]);
  useEffect(() => {
    if (!mini) return;
    document.documentElement.classList.add("rw-mini-open");
    return () => document.documentElement.classList.remove("rw-mini-open");
  }, [mini]);
}

let sheetsOpen = 0;

function isSheetEntry(state: unknown): boolean {
  return typeof state === "object" && state !== null && (state as { rwPlayer?: boolean }).rwPlayer === true;
}

/** ResizeHandles are the floating window's grab zones: both sides and all
 * four corners (the height follows the picture's shape, so the top and
 * bottom edges are left to moving and the title bar). Double-click one to
 * go back to the default size. */
function ResizeHandles({
  onDown,
  onMove,
  onUp,
  onReset,
}: {
  onDown: (e: ResizeEdge) => (ev: ReactPointerEvent<HTMLDivElement>) => void;
  onMove: (ev: ReactPointerEvent<HTMLDivElement>) => void;
  onUp: () => void;
  onReset: () => void;
}) {
  const zones: { edge: ResizeEdge; className: string }[] = [
    { edge: "l", className: "inset-y-4 -left-1 w-2.5 cursor-ew-resize" },
    { edge: "r", className: "inset-y-4 -right-1 w-2.5 cursor-ew-resize" },
    { edge: "tl", className: "-top-1 -left-1 size-4 cursor-nwse-resize" },
    { edge: "tr", className: "-top-1 -right-1 size-4 cursor-nesw-resize" },
    { edge: "bl", className: "-bottom-1 -left-1 size-5 cursor-nesw-resize" },
    { edge: "br", className: "-bottom-1 -right-1 size-5 cursor-nwse-resize" },
  ];
  return (
    <>
      {zones.map((z) => (
        <div
          key={z.edge}
          className={`absolute z-30 touch-none ${z.className}`}
          onPointerDown={onDown(z.edge)}
          onPointerMove={onMove}
          onPointerUp={onUp}
          onPointerCancel={onUp}
          onDoubleClick={onReset}
          title="Drag to resize · double-click for the default size"
          aria-hidden="true"
        >
          {z.edge === "br" && (
            <svg viewBox="0 0 16 16" className="pointer-events-none absolute right-1.5 bottom-1.5 size-3 text-muted opacity-60" fill="none" stroke="currentColor" strokeWidth="1.5">
              <path d="M14 6l-8 8M14 10l-4 4" />
            </svg>
          )}
        </div>
      ))}
    </>
  );
}
