import { Link } from "react-router";

/** WatchButton opens the built-in browser player for a channel. */
export function WatchButton({ channelId, compact = false }: { channelId: number; compact?: boolean }) {
  return (
    <Link
      to={`/watch/${channelId}`}
      onClick={(e) => e.stopPropagation()}
      title="Watch live in the browser"
      className={`inline-flex shrink-0 items-center gap-1 rounded-md bg-accent font-medium text-white hover:bg-accent/85 ${
        compact ? "px-2 py-0.5 text-xs" : "px-2.5 py-1 text-sm"
      }`}
    >
      ▶ Watch
    </Link>
  );
}
