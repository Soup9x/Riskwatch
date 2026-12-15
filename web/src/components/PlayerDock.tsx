import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { useChannel, useMyOutputs } from "../api/queries";
import { clampPosition, DockContext, dockWidth, watchPath, type Dock, type DockMode, type DockTarget, type Point } from "../lib/dock";
import { playLinks } from "../lib/play";
import { CloseIcon, ExitFullscreenIcon, FullscreenIcon, GrowIcon, MinimizeIcon, PopOutIcon, RestoreIcon, ShrinkIcon } from "./icons";
import { LivePlayer } from "./LivePlayer";
import { LiveBadge } from "./ui";

const SIZE_KEY = "riskwatch.player.size";

function savedSize(): Exclude<DockMode, "tab"> {
  try {
    return localStorage.getItem(SIZE_KEY) === "small" ? "small" : "large";
  } catch {
    return "large";
  }
}

/**
 * DockProvider holds the floating player. It sits above the page routes, so
 * a stream keeps playing while you move between pages. Only one thing plays
 * at a time: opening another channel replaces it, and closing stops the
 * stream (the player unmounts and the server releases the connection).
 */
export function DockProvider({ children }: { children: ReactNode }) {
  const [target, setTarget] = useState<DockTarget | null>(null);
  const [mode, setMode] = useState<DockMode>(savedSize);
  const [pos, setPos] = useState<Point | null>(null);

  const open = useCallback((t: DockTarget) => {
    setTarget(t);
    // A new pick comes back up from the bottom tab.
    setMode((m) => (m === "tab" ? savedSize() : m));
  }, []);
  const close = useCallback(() => setTarget(null), []);
  const dock = useMemo<Dock>(() => ({ target, open, close }), [target, open, close]);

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
      {target && <PlayerDock target={target} mode={mode} onMode={changeMode} pos={pos} onPos={setPos} onClose={close} />}
    </DockContext>
  );
}

function PlayerDock({
  target,
  mode,
  onMode,
  pos,
  onPos,
  onClose,
}: {
  target: DockTarget;
  mode: DockMode;
  onMode: (m: DockMode) => void;
  pos: Point | null;
  onPos: (p: Point) => void;
  onClose: () => void;
}) {
  const channel = useChannel(target.kind === "channel" ? target.id : null);
  const out = useMyOutputs();
  const external = target.kind === "channel" && out.data ? playLinks(out.data.stream_url_template, target.id).playlist : undefined;
  const c = target.kind === "channel" ? channel.data : undefined;
  const title = target.title ?? (c ? `${c.number != null ? `${c.number} · ` : ""}${c.name}` : target.kind === "stream" ? "Event feed" : "Loading…");

  const winRef = useRef<HTMLDivElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const drag = useRef<{ dx: number; dy: number } | null>(null);
  const [vw, setVw] = useState(() => window.innerWidth);
  const [fullscreen, setFullscreen] = useState(false);
  const width = dockWidth(mode === "small" ? "small" : "large", vw);

  // Keep the window on screen when the browser or the window size changes.
  const reclamp = useCallback(() => {
    const el = winRef.current;
    if (!el || !pos) return;
    const r = el.getBoundingClientRect();
    const next = clampPosition(pos, r.width, r.height, window.innerWidth, window.innerHeight);
    if (next.x !== pos.x || next.y !== pos.y) onPos(next);
  }, [pos, onPos]);
  useLayoutEffect(reclamp, [reclamp, width, mode]);
  useEffect(() => {
    const onResize = () => {
      setVw(window.innerWidth);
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

  const placement = pos ? { left: pos.x, top: pos.y } : { right: 24, bottom: 24 };
  const iconBtn = "inline-flex rounded-lg p-1.5 text-muted transition-colors hover:bg-panel-hover hover:text-strong";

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
          className="flex cursor-grab touch-none select-none items-center gap-2 border-b border-border bg-[#141417] py-2 pr-2 pl-3 active:cursor-grabbing"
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
          <span className="min-w-0 flex-1 truncate text-sm font-semibold text-strong">{title}</span>
          <a
            href={watchPath(target)}
            target="_blank"
            rel="noopener"
            onClick={onClose}
            className={iconBtn}
            title="Open in a new tab"
            aria-label="Open in a new tab"
          >
            <PopOutIcon />
          </a>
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
            onClick={onClose}
            className="ml-0.5 inline-flex rounded-lg bg-accent p-1.5 text-white transition-colors hover:bg-accent-hover"
            title="Close and stop the stream"
            aria-label="Close player and stop the stream"
          >
            <CloseIcon />
          </button>
        </div>
        <div ref={bodyRef} className="rw-player-body relative p-2">
          <LivePlayer
            key={`${target.kind}:${target.id}`}
            channelId={target.kind === "channel" ? target.id : 0}
            streamId={target.kind === "stream" ? target.id : undefined}
            externalHref={external}
          />
          {fullscreen && (
            <button
              type="button"
              onClick={toggleFullscreen}
              className="absolute top-4 right-4 inline-flex rounded-lg bg-black/60 p-2 text-white opacity-60 transition-opacity hover:opacity-100"
              title="Exit fullscreen"
              aria-label="Exit fullscreen"
            >
              <ExitFullscreenIcon size={20} />
            </button>
          )}
        </div>
      </div>

      {mode === "tab" && (
        <div className="rw-pop fixed bottom-4 left-1/2 z-50 flex max-w-[92vw] -translate-x-1/2 items-center gap-2 rounded-full border border-[#2a2a30] bg-[#141417] py-1.5 pr-1.5 pl-3 shadow-2xl shadow-black/80 ring-1 ring-accent/25">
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
            onClick={onClose}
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
