import { useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useSaveChannel, useSearch } from "../api/queries";
import type { Stream } from "../api/types";
import { Badge, Button, Empty, ErrorText, Highlight, Input, Logo, PageHeader } from "../components/ui";
import { WatchButton, WatchLink } from "../components/WatchButton";
import { EventRow } from "../components/sports";
import { useOpenEvent, useSpoilerFree } from "../lib/sportsHooks";
import { useDebounced } from "../lib/useDebounced";
import { useUser } from "../lib/user";

export default function SearchPage() {
  const [params, setParams] = useSearchParams();
  const [q, setQ] = useState(params.get("q") ?? "");
  const query = useDebounced(q.trim(), 200);
  const result = useSearch(query);

  // Keep the URL in sync so searches can be bookmarked and shared.
  useEffect(() => {
    const next = new URLSearchParams(params);
    if (query) next.set("q", query);
    else next.delete("q");
    if (next.toString() !== params.toString()) setParams(next, { replace: true });
  }, [query, params, setParams]);

  // Follow searches started from the sidebar box while this page is open
  // (adjusting state during render, as React recommends over an effect).
  const urlQ = params.get("q") ?? "";
  const [seenUrlQ, setSeenUrlQ] = useState(urlQ);
  if (urlQ !== seenUrlQ) {
    setSeenUrlQ(urlQ);
    if (q.trim() !== urlQ) setQ(urlQ);
  }

  const isAdmin = useUser().role === "admin";
  const spoilerFree = useSpoilerFree();
  const openEvent = useOpenEvent();
  const data = result.data;
  return (
    <section>
      <PageHeader
        title="Search"
        subtitle="Find games, channels and provider streams. Words can be in any order; punctuation doesn't matter."
      />
      <Input
        autoFocus
        value={q}
        onChange={(e) => setQ(e.target.value)}
        placeholder="e.g. lions bears, f1 quali, espn, nba 01"
        className="mb-5 w-full !py-2 !text-base"
        type="search"
      />
      <ErrorText error={result.error} />
      {!query && <Empty>Type to search games, race sessions, channels and every stream your providers list.</Empty>}
      {query && data && data.events.length > 0 && (
        <div className="mb-6">
          <h2 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted">
            Games and sessions <span className="tabular-nums">({data.events_total})</span>
          </h2>
          <div className="divide-y divide-border overflow-hidden rounded-2xl border border-border bg-panel">
            {data.events.map((e) => (
              <EventRow key={e.id} e={e} spoilerFree={spoilerFree} onOpen={openEvent} showDay />
            ))}
          </div>
        </div>
      )}
      {query && data && (
        <div className="grid gap-6 lg:grid-cols-2">
          <div>
            <h2 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted">
              Channels <span className="tabular-nums">({data.channels_total})</span>
            </h2>
            {data.channels.length === 0 && <p className="text-sm text-muted">No channels match.</p>}
            <ul className="flex flex-col gap-1">
              {data.channels.map((c) => (
                <li key={c.id} className="flex items-center gap-2 rounded-xl border border-border bg-panel pr-2 hover:bg-panel-hover">
                  <RowLink isAdmin={isAdmin} id={c.id} className="flex min-w-0 flex-1 items-center gap-2 px-3 py-2">
                    <span className="w-10 text-right text-xs tabular-nums text-muted">{c.number ?? "—"}</span>
                    <Logo src={c.logo_url} name={c.name} />
                    <span className="min-w-0 flex-1 truncate font-medium">
                      <Highlight text={c.name} query={query} />
                    </span>
                    {c.group_name && <span className="text-xs text-muted">{c.group_name}</span>}
                    <Badge tone={c.active_stream_count > 0 ? "ok" : "warn"}>
                      {c.active_stream_count} stream{c.active_stream_count === 1 ? "" : "s"}
                    </Badge>
                  </RowLink>
                  {c.enabled && c.active_stream_count > 0 && <WatchButton channelId={c.id} compact />}
                </li>
              ))}
            </ul>
          </div>
          <div>
            <h2 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted">
              Provider streams <span className="tabular-nums">({data.streams_total})</span>
            </h2>
            {data.streams.length === 0 && <p className="text-sm text-muted">No provider streams match.</p>}
            <ul className="flex flex-col gap-1">
              {data.streams.map((s) => (
                <StreamResult key={s.id} s={s} query={query} />
              ))}
            </ul>
            {data.streams_total > data.streams.length && (
              <p className="mt-2 text-xs text-muted">Showing the first {data.streams.length}. Add more words to narrow it down.</p>
            )}
          </div>
        </div>
      )}
    </section>
  );
}

function StreamResult({ s, query }: { s: Stream; query: string }) {
  const save = useSaveChannel();
  return (
    <li className="flex items-center gap-2 rounded-xl border border-border bg-panel px-3 py-2">
      <Logo src={s.tvg_logo} name={s.name} />
      <div className="min-w-0 flex-1">
        <div className="truncate" title="Name exactly as the provider lists it">
          <Highlight text={s.name} query={query} />
        </div>
        <div className="truncate text-xs text-muted">
          {s.provider_name} · <Highlight text={s.group_title || "no group"} query={query} />
        </div>
      </div>
      {s.channel_count > 0 ? (
        <Badge>in {s.channel_count} channel{s.channel_count > 1 ? "s" : ""}</Badge>
      ) : save.data ? (
        <Link to={`/channels?channel=${save.data.id}`} className="text-xs text-ok">
          Created #{save.data.number}
        </Link>
      ) : (
        <Button
          disabled={save.isPending}
          title="Create a channel with this stream, keeping the provider's name"
          onClick={() => save.mutate({ input: { name: s.name, logo_url: s.tvg_logo, tvg_id: s.tvg_id, stream_ids: [s.id] } })}
        >
          + Channel
        </Button>
      )}
      {save.error && <span className="text-xs text-live">{save.error.message}</span>}
    </li>
  );
}

/** RowLink opens a channel for editing (admins) or in the player (viewers). */
function RowLink({ isAdmin, id, className, children }: { isAdmin: boolean; id: number; className: string; children: ReactNode }) {
  if (isAdmin) {
    return (
      <Link to={`/channels?channel=${id}`} className={className}>
        {children}
      </Link>
    );
  }
  return (
    <WatchLink target={{ kind: "channel", id }} className={className}>
      {children}
    </WatchLink>
  );
}
