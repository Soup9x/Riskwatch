import { useMemo } from "react";
import { useSearchParams } from "react-router";
import { useMySports, useSportsEvents } from "../api/queries";
import type { SportsEvent, WatchChannel } from "../api/types";
import { isLive, isWatchable, mainFeeds } from "./sports";
import { useMinute } from "./useMinute";

/** useSpoilerFree is the user's spoiler-free setting (on until known). */
export function useSpoilerFree(): boolean {
  return useMySports().data?.spoiler_free ?? true;
}

/** useOpenEvent opens the event window (?event=<id>) over the current page. */
export function useOpenEvent(): (id: number) => void {
  const [params, setParams] = useSearchParams();
  return (id: number) => {
    const next = new URLSearchParams(params);
    next.set("event", String(id));
    setParams(next);
  };
}

/** firstWatch is what the main Watch button plays: an event channel, a guide channel, then a main feed. */
export function firstWatch(e: SportsEvent): {
  channel?: WatchChannel;
  stream?: SportsEvent["streams"][number];
} {
  const ch = e.channels.find((c) => c.kind === "event" && !c.feed) ?? e.channels.find((c) => c.kind === "event") ?? e.channels[0];
  if (ch) return { channel: ch };
  const s = mainFeeds(e)[0];
  return s ? { stream: s } : {};
}

/** useLiveNow lists the games live now that a channel or feed carries, for
 * the player's channel switcher. */
export function useLiveNow(): {
  live: SportsEvent[];
  all: SportsEvent[];
  loading: boolean;
} {
  const now = useMinute();
  const hour = Math.floor(now.getTime() / 3_600_000) * 3_600_000;
  const win = useMemo(
    () => ({
      from: new Date(hour - 12 * 3_600_000).toISOString(),
      to: new Date(hour + 12 * 3_600_000).toISOString(),
    }),
    [hour],
  );
  const q = useSportsEvents({ ...win, watch: true, limit: 500 });
  const all = useMemo(() => q.data?.items ?? [], [q.data]);
  const live = useMemo(() => all.filter((e) => isLive(e, now) && isWatchable(e)), [all, now]);
  return { live, all, loading: q.isLoading };
}
