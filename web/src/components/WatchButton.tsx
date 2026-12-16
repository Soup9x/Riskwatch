import type { MouseEvent, ReactNode } from "react";
import { MAX_TILES, opensInNewTab, sameTarget, useDock, watchPath, type DockTarget } from "../lib/dock";
import { PlayIcon, PlusIcon } from "./icons";
import { watchClass } from "../lib/watchStyle";

/**
 * WatchLink opens the floating player for a channel or event feed, above
 * the current page. It is a real link to the dedicated player page, so
 * Ctrl/Cmd-click or middle-click still opens it in a new tab.
 */
export function WatchLink({
  target,
  className,
  title,
  onWatch,
  children,
}: {
  target: DockTarget;
  className?: string;
  title?: string;
  /** Called after the player opens, e.g. to close the window the link was in. */
  onWatch?: () => void;
  children: ReactNode;
}) {
  const dock = useDock();
  const onClick = (e: MouseEvent<HTMLAnchorElement>) => {
    e.stopPropagation();
    if (opensInNewTab(e)) return;
    e.preventDefault();
    dock.open(target);
    onWatch?.();
  };
  return (
    <a href={watchPath(target)} onClick={onClick} className={className} title={title}>
      {children}
    </a>
  );
}

/**
 * AddToMultiview plays a channel or feed next to what the floating player
 * already plays. It only shows while something plays (else Watch does the
 * same) and the target isn't playing yet. The player checks the connection
 * limits first and explains if there's no room.
 */
export function AddToMultiview({ target, compact = true, ghost = false }: { target: DockTarget; compact?: boolean; ghost?: boolean }) {
  const dock = useDock();
  if (dock.tiles.length === 0 || dock.tiles.some((t) => sameTarget(t, target))) return null;
  const full = dock.tiles.length >= MAX_TILES;
  return (
    <button
      type="button"
      onClick={(e) => {
        e.stopPropagation();
        dock.add(target);
      }}
      title={full ? "Multiview is full: replace a tile with this" : "Add to multiview: watch it alongside what's playing"}
      aria-label="Add to multiview"
      className={`inline-flex shrink-0 items-center justify-center rounded-full border transition-colors ${
        ghost ? "border-border text-muted hover:border-raised-line hover:text-strong" : "border-accent-line text-accent-fg hover:bg-accent-soft"
      } ${
        compact ? "h-[22px] w-[22px]" : "h-8 w-8"
      }`}
    >
      <PlusIcon size={compact ? 12 : 14} />
    </button>
  );
}

/** WatchButton opens the built-in browser player for a channel, with an
 * Add to multiview button beside it while something plays. `ghost` is the
 * outline style for games that haven't started. */
export function WatchButton({
  channelId,
  compact = false,
  ghost = false,
  onWatch,
}: {
  channelId: number;
  compact?: boolean;
  ghost?: boolean;
  onWatch?: () => void;
}) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1">
      <WatchLink
        target={{ kind: "channel", id: channelId }}
        onWatch={onWatch}
        title={ghost ? "Watch in the browser (not started yet)" : "Watch live in the browser"}
        className={watchClass(compact, ghost)}
      >
        <PlayIcon size={compact ? 10 : 12} />
        Watch
      </WatchLink>
      <AddToMultiview target={{ kind: "channel", id: channelId }} compact={compact} ghost={ghost} />
    </span>
  );
}
