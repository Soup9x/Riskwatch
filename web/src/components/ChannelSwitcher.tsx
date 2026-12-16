import { useState } from "react";
import { useChannels } from "../api/queries";
import { sameTarget, type DockTarget } from "../lib/dock";
import { eventFor, eventSubtitle, eventTitle, feedOptions, leagueLabel, watchTargetOf } from "../lib/sports";
import { useLiveNow } from "../lib/sportsHooks";
import { useDebounced } from "../lib/useDebounced";
import { CloseIcon, SearchIcon } from "./icons";
import { Input, LiveBadge } from "./ui";

/**
 * ChannelSwitcher picks something else to play without leaving the player:
 * another feed of the game on now (home, away, national, alternate views),
 * another live game, or any channel. Scores are never shown here, so it is
 * safe in spoiler-free mode.
 */
export function ChannelSwitcher({
  heading,
  current,
  playing = [],
  onPick,
  onClose,
}: {
  heading: string;
  /** What the tile being switched plays now (null when adding a tile). */
  current: DockTarget | null;
  /** Everything the player plays, marked in the lists. */
  playing?: DockTarget[];
  onPick: (t: DockTarget) => void;
  onClose: () => void;
}) {
  const { live, all, loading } = useLiveNow();
  const game = eventFor(all, current);
  const options = game ? feedOptions(game) : [];
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim(), 250);
  const channels = useChannels({ q: query || undefined, limit: 12 });
  const playable = (channels.data?.items ?? []).filter((c) => c.enabled && c.active_stream_count > 0);
  const isPlaying = (t: DockTarget) => playing.some((p) => sameTarget(p, t));
  const row = "flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors hover:bg-panel-hover";

  return (
    <div className="flex max-h-full flex-col overflow-hidden rounded-xl border border-[#2a2a30] bg-panel shadow-2xl shadow-black/80">
      <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
        <h3 className="flex-1 truncate font-display text-base font-bold text-strong">{heading}</h3>
        <button
          type="button"
          onClick={onClose}
          className="rounded-lg p-1.5 text-muted hover:bg-panel-hover hover:text-strong"
          aria-label="Close"
          title="Close"
        >
          <CloseIcon />
        </button>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 py-3">
        {game && options.length > 1 && (
          <section>
            <h4 className="mb-1.5 text-xs font-medium uppercase tracking-wide text-muted">
              Feeds of {eventTitle(game)}
              {eventSubtitle(game) && <span className="normal-case"> · {eventSubtitle(game)}</span>}
            </h4>
            <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
              {options.map((o) => {
                const on = sameTarget(o.target, current);
                return (
                  <button
                    key={`${o.target.kind}:${o.target.id}`}
                    type="button"
                    disabled={on}
                    onClick={() => onPick(o.target)}
                    className={`flex min-w-0 flex-col rounded-lg border px-2.5 py-1.5 text-left transition-colors ${
                      on ? "border-accent-line bg-accent-soft" : "border-border bg-field hover:border-accent-line"
                    }`}
                    title={o.detail}
                  >
                    <span className="flex items-center gap-1.5 text-sm font-semibold text-strong">
                      <span className="truncate">{o.label}</span>
                      {o.alternate && <span className="rounded bg-panel-hover px-1 text-[10px] font-normal text-muted">alternate</span>}
                      {on && <span className="ml-auto text-[10px] font-normal text-accent-fg">playing</span>}
                    </span>
                    <span className="truncate text-xs text-muted">{o.detail}</span>
                  </button>
                );
              })}
            </div>
          </section>
        )}

        <section>
          <h4 className="mb-1.5 text-xs font-medium uppercase tracking-wide text-muted">Live now</h4>
          {loading && <p className="text-sm text-muted">Loading…</p>}
          {!loading && live.length === 0 && <p className="text-sm text-muted">No game with a channel or feed is live right now.</p>}
          <ul className="flex flex-col">
            {live.map((e) => {
              const t = watchTargetOf(e);
              if (!t) return null;
              const on = sameTarget(t, current) || (current !== null && eventFor([e], current) !== undefined);
              const elsewhere = !on && feedOptions(e).some((o) => isPlaying(o.target));
              const ways = feedOptions(e).length;
              return (
                <li key={e.id}>
                  <button type="button" className={`${row} ${on ? "bg-accent-soft" : ""}`} disabled={on} onClick={() => onPick(t)}>
                    <span className="w-14 shrink-0 truncate text-xs font-medium uppercase text-muted">{leagueLabel(e)}</span>
                    <span className="min-w-0 flex-1 truncate">
                      <span className="font-medium text-strong">{eventTitle(e)}</span>
                      {eventSubtitle(e) && <span className="ml-1.5 text-accent-fg">{eventSubtitle(e)}</span>}
                    </span>
                    {ways > 1 && <span className="shrink-0 text-xs text-muted">{ways} feeds</span>}
                    {on ? (
                      <span className="shrink-0 text-xs text-accent-fg">playing</span>
                    ) : elsewhere ? (
                      <span className="shrink-0 text-xs text-muted">in another tile</span>
                    ) : (
                      <LiveBadge />
                    )}
                  </button>
                </li>
              );
            })}
          </ul>
        </section>

        <section>
          <h4 className="mb-1.5 text-xs font-medium uppercase tracking-wide text-muted">Channels</h4>
          <label className="relative mb-1.5 block">
            <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted">
              <SearchIcon size={14} />
            </span>
            <Input
              className="w-full !pl-8"
              placeholder="Find a channel"
              value={q}
              onChange={(e) => setQ(e.target.value)}
              aria-label="Find a channel"
            />
          </label>
          {query && playable.length === 0 && !channels.isFetching && <p className="text-sm text-muted">No playable channel matches.</p>}
          <ul className="flex flex-col">
            {playable.map((c) => {
              const t: DockTarget = { kind: "channel", id: c.id };
              const on = sameTarget(t, current);
              return (
                <li key={c.id}>
                  <button type="button" className={`${row} ${on ? "bg-accent-soft" : ""}`} disabled={on} onClick={() => onPick(t)}>
                    <span className="w-10 shrink-0 text-right text-xs tabular-nums text-muted">{c.number ?? "—"}</span>
                    <span className="min-w-0 flex-1 truncate font-medium">{c.name}</span>
                    {on ? (
                      <span className="text-xs text-accent-fg">playing</span>
                    ) : (
                      isPlaying(t) && <span className="text-xs text-muted">in another tile</span>
                    )}
                  </button>
                </li>
              );
            })}
          </ul>
        </section>
      </div>
    </div>
  );
}
