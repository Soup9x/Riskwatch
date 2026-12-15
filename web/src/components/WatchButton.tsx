import type { MouseEvent, ReactNode } from "react";
import { opensInNewTab, useDock, watchPath, type DockTarget } from "../lib/dock";
import { PlayIcon } from "./icons";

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

/** WatchButton opens the built-in browser player for a channel. */
export function WatchButton({ channelId, compact = false, onWatch }: { channelId: number; compact?: boolean; onWatch?: () => void }) {
  return (
    <WatchLink
      target={{ kind: "channel", id: channelId }}
      onWatch={onWatch}
      title="Watch live in the browser"
      className={`inline-flex shrink-0 items-center gap-1.5 rounded-full bg-accent font-semibold text-white shadow-sm shadow-accent/30 transition-colors hover:bg-accent-hover ${
        compact ? "px-2.5 py-0.5 text-xs" : "px-3.5 py-1.5 text-sm"
      }`}
    >
      <PlayIcon size={compact ? 10 : 12} />
      Watch
    </WatchLink>
  );
}
