import { useSearchParams } from "react-router";
import { useMySports } from "../api/queries";
import type { SportsEvent, WatchChannel } from "../api/types";
import { mainFeeds } from "./sports";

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
export function firstWatch(e: SportsEvent): { channel?: WatchChannel; stream?: SportsEvent["streams"][number] } {
  const ch = e.channels.find((c) => c.kind === "event" && !c.feed) ?? e.channels.find((c) => c.kind === "event") ?? e.channels[0];
  if (ch) return { channel: ch };
  const s = mainFeeds(e)[0];
  return s ? { stream: s } : {};
}
