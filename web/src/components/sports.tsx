import { useEffect, useState, type MouseEvent, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useMySports, useSportsEvent, useSportsEvents, useUpdateMySports } from "../api/queries";
import { firstWatch, PaneContext, useDetailsPane, useOpenGame, useSpoilerFree } from "../lib/sportsHooks";
import { useWide } from "../lib/useWide";
import type { SportsEvent, SportsTeamRef, WatchChannel } from "../api/types";
import {
  alternateFeeds,
  countdown,
  eventSubtitle,
  eventTitle,
  isLive,
  isOver,
  isWaiting,
  mainFeeds,
  scoreLine,
  startLabel,
  statusText,
} from "../lib/sports";
import { formatDateTime } from "../lib/time";
import { useUser } from "../lib/user";
import { Badge, Empty, ErrorText, LiveBadge, Logo, Modal } from "./ui";
import { AddToMultiview, WatchButton, WatchLink } from "./WatchButton";
import { watchClass } from "../lib/watchStyle";
import { PlayIcon } from "./icons";



/** EventModalHost shows the event window when the URL names one. Mounted once in Layout. */
export function EventModalHost() {
  const [params, setParams] = useSearchParams();
  const id = Number(params.get("event")) || null;
  if (!id) return null;
  const close = () => {
    const next = new URLSearchParams(params);
    next.delete("event");
    setParams(next);
  };
  return <EventModal id={id} onClose={close} />;
}

function teamName(t: SportsTeamRef) {
  return t.short_name || t.name;
}

/** StatusBadge shows live, ended, postponed or canceled; nothing for plain upcoming events. */
export function StatusBadge({ e, spoilerFree }: { e: SportsEvent; spoilerFree: boolean }) {
  const text = statusText(e, spoilerFree);
  if (!text) return null;
  if (isLive(e)) return <LiveBadge label={text.toUpperCase() === "LIVE" ? "LIVE" : text} />;
  const tone = e.status === "postponed" || e.status === "canceled" ? "warn" : "muted";
  return (
    <Badge tone={tone} title={spoilerFree ? undefined : e.status_detail}>
      {text}
    </Badge>
  );
}

/**
 * Score shows the score, or in spoiler-free mode a "Show score" button that
 * reveals it for this event only (until the page is left).
 */
export function Score({ e, spoilerFree }: { e: SportsEvent; spoilerFree: boolean }) {
  const [shown, setShown] = useState(false);
  const line = scoreLine(e, false);
  if (!line) return null;
  if (spoilerFree && !shown) {
    return (
      <button
        type="button"
        onClick={(ev) => {
          ev.stopPropagation();
          setShown(true);
        }}
        className="shrink-0 whitespace-nowrap rounded-full border border-border px-2 py-0.5 text-[11px] text-muted hover:border-accent-line hover:text-fg"
        title="Spoiler-free mode hides scores"
      >
        Show score
      </button>
    );
  }
  return <span className="text-sm font-semibold tabular-nums text-strong">{line}</span>;
}

/** Matchup shows "Away at Home" with logos for games, else the event title. */
export function Matchup({ e, large = false }: { e: SportsEvent; large?: boolean }) {
  const sub = eventSubtitle(e);
  if (e.home && e.away && e.source !== "provider") {
    return (
      <div className={`flex min-w-0 flex-col ${large ? "gap-2" : "gap-1"}`}>
        {[e.away, e.home].map((t, i) => (
          // Away first, home second; a quiet "@" marks the home team.
          <div key={t.id} className="flex min-w-0 items-center gap-2" title={i === 1 ? `Home: ${t.name}` : `Away: ${t.name}`}>
            <span className="w-3 shrink-0 text-center text-xs text-muted/70" aria-hidden="true">
              {i === 1 ? "@" : ""}
            </span>
            <Logo src={t.logo_url} name={t.abbreviation || t.name} />
            <span className={`truncate ${large ? "text-base" : "text-sm"} font-semibold text-strong`}>
              <span className="sr-only">{i === 1 ? "at " : ""}</span>
              {large ? t.name : teamName(t)}
            </span>
          </div>
        ))}
      </div>
    );
  }
  return (
    <div className="min-w-0">
      <div className={`truncate font-semibold text-strong ${large ? "text-base" : "text-sm"}`}>{eventTitle(e)}</div>
      {sub && <div className="truncate text-sm text-accent-fg">{sub}</div>}
    </div>
  );
}


/** WaitingBadge marks a live game whose every event channel shows the provider's waiting screen. */
export function WaitingBadge({ e }: { e: SportsEvent }) {
  if (!isLive(e) || !isWaiting(e)) return null;
  return (
    <Badge
      tone="warn"
      title="Every stream of this game shows the provider's “waiting for the live signal” screen. Riskwatch switches to a stream that shows the game as soon as one does."
    >
      Waiting for signal
    </Badge>
  );
}

/** QuickWatch is the event's main Watch button, or nothing when there is nothing to play. */
export function QuickWatch({ e }: { e: SportsEvent }) {
  const w = firstWatch(e);
  // Red is for what is on now; games that haven't started get an outline.
  const ghost = !isLive(e);
  if (w.channel) return <WatchButton channelId={w.channel.channel_id} compact ghost={ghost} />;
  if (w.stream) {
    const target = { kind: "stream" as const, id: w.stream.stream_id, title: w.stream.feed ? `${eventTitle(e)} · ${w.stream.feed}` : eventTitle(e) };
    return (
      <span className="inline-flex shrink-0 items-center gap-1">
        <WatchLink
          target={target}
          title="Watch this feed in the browser"
          className={watchClass(true, ghost)}
        >
          <PlayIcon size={10} />
          Watch
        </WatchLink>
        <AddToMultiview target={target} ghost={ghost} />
      </span>
    );
  }
  return null;
}

/** EventCard is a big tile for the Live Events page. */
export function EventCard({ e, spoilerFree, onOpen }: { e: SportsEvent; spoilerFree: boolean; onOpen: (id: number) => void }) {
  const live = isLive(e);
  const left = countdown(e);
  const where = e.channels.length + mainFeeds(e).length;
  return (
    <div
      role="button"
      tabIndex={0}
      onClick={() => onOpen(e.id)}
      onKeyDown={(ev) => ev.key === "Enter" && onOpen(e.id)}
      className={`flex cursor-pointer flex-col gap-3 rounded-2xl border bg-panel p-4 text-left transition-colors hover:bg-panel-hover ${
        live ? "border-accent-line" : "border-border"
      }`}
    >
      <div className="flex items-center gap-2 text-xs text-muted">
        <span className="truncate font-medium uppercase tracking-wide">{e.league_abbreviation || e.league_name}</span>
        <span className="ml-auto shrink-0">
          {live || isOver(e) ? <StatusBadge e={e} spoilerFree={spoilerFree} /> : <span className="tabular-nums">{startLabel(e)}{left && ` · ${left}`}</span>}
        </span>
      </div>
      <Matchup e={e} />
      <div className="mt-auto flex items-center gap-2">
        <Score e={e} spoilerFree={spoilerFree} />
        <span className="ml-auto flex items-center gap-2">
          <WaitingBadge e={e} />
          {where > 1 && <span className="text-xs text-muted">{where} ways to watch</span>}
          <QuickWatch e={e} />
        </span>
      </div>
    </div>
  );
}

/** EventRow is one line in a list of events (schedule, calendar day, search). */
export function EventRow({
  e,
  spoilerFree,
  onOpen,
  showDay,
  compact,
  hideTime,
}: {
  e: SportsEvent;
  spoilerFree: boolean;
  onOpen: (id: number) => void;
  showDay?: boolean;
  /** hideTime leaves the start time out, for rows under a time-slot header. */
  hideTime?: boolean;
  /** compact leaves out logos and counts, for narrow columns. */
  compact?: boolean;
}) {
  const sub = eventSubtitle(e);
  const when = showDay
    ? new Date(e.start_at).toLocaleString(undefined, { weekday: "short", month: "short", day: "numeric", ...(e.time_tbd ? {} : { hour: "numeric", minute: "2-digit" }) })
    : startLabel(e);
  return (
    <div
      role="button"
      tabIndex={0}
      onClick={() => onOpen(e.id)}
      onKeyDown={(ev) => ev.key === "Enter" && onOpen(e.id)}
      className="flex cursor-pointer items-center gap-3 px-3 py-2 hover:bg-panel-hover"
    >
      {!hideTime && <span className={`${showDay ? "w-36" : "w-20"} shrink-0 text-sm tabular-nums text-muted`}>{when}</span>}
      {!compact && e.home && e.away && e.source !== "provider" ? (
        <span className="flex shrink-0 gap-1">
          <Logo src={e.away.logo_url} name={e.away.abbreviation || e.away.name} />
          <Logo src={e.home.logo_url} name={e.home.abbreviation || e.home.name} />
        </span>
      ) : null}
      <div className="min-w-0 flex-1">
        <div className="truncate text-sm">
          <span className="font-medium text-strong">{eventTitle(e)}</span>
          {sub && <span className="ml-2 text-accent-fg">{sub}</span>}
        </div>
        <div className="truncate text-xs text-muted">
          {e.league_abbreviation || e.league_name}
          {e.venue && ` · ${e.venue}`}
          {e.city && ` · ${e.city}`}
        </div>
      </div>
      <Score e={e} spoilerFree={spoilerFree} />
      <StatusBadge e={e} spoilerFree={spoilerFree} />
      <WaitingBadge e={e} />
      {!compact && (e.channels.length > 0 || e.streams.length > 0) && (
        <span className="hidden shrink-0 text-xs text-muted sm:inline">
          {e.channels.length > 0 && `${e.channels.length} channel${e.channels.length === 1 ? "" : "s"}`}
          {e.channels.length > 0 && e.streams.length > 0 && " · "}
          {e.streams.length > 0 && `${e.streams.length} feed${e.streams.length === 1 ? "" : "s"}`}
        </span>
      )}
      <QuickWatch e={e} />
    </div>
  );
}

/** FollowButton follows or unfollows a team or a whole league. */
export function FollowButton({ kind, id, ids, label }: { kind: "team" | "league"; id: number; ids?: number[]; label?: string }) {
  const mine = useMySports();
  const update = useUpdateMySports();
  if (!mine.data) return null;
  // ids: several leagues shown as one (the same league from two sources) follow together.
  const group = ids && ids.length > 0 ? ids : [id];
  const list = kind === "team" ? mine.data.teams : mine.data.leagues;
  const on = list.some((x) => group.includes(x.id));
  const toggle = (ev: MouseEvent) => {
    ev.stopPropagation();
    const next = list.map((x) => x.id).filter((x) => !group.includes(x));
    if (!on) next.push(...group);
    update.mutate(kind === "team" ? { team_ids: next } : { league_ids: next });
  };
  return (
    <button
      type="button"
      onClick={toggle}
      disabled={update.isPending}
      aria-pressed={on}
      title={on ? "Unfollow" : "Follow"}
      className={`inline-flex shrink-0 items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium transition-colors disabled:opacity-60 ${
        on ? "border-accent-line bg-accent-soft text-accent-fg" : "border-border text-muted hover:border-accent-line hover:text-fg"
      }`}
    >
      <span aria-hidden="true">{on ? "★" : "☆"}</span>
      {label ?? (on ? "Following" : "Follow")}
    </button>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">{title}</h3>
      {children}
    </div>
  );
}

function ChannelLine({ c, onWatch }: { c: WatchChannel; onWatch: () => void }) {
  const note =
    c.kind === "event"
      ? c.feed
        ? `Event channel · ${c.feed}`
        : "Event channel"
      : c.programme
        ? `Guide: ${c.programme}`
        : "Shows it in the guide";
  return (
    <li className="flex items-center gap-3 rounded-xl border border-border bg-field px-3 py-2">
      <span className="w-12 shrink-0 text-right text-xs tabular-nums text-muted">{c.number ?? "—"}</span>
      <Logo src={c.logo_url} name={c.name} />
      <div className="min-w-0 flex-1">
        <div className="truncate text-sm font-medium text-strong">{c.name}</div>
        <div className="truncate text-xs text-muted">{note}</div>
      </div>
      {c.waiting && (
        <Badge tone="warn" title="Its streams show the provider's “waiting for the live signal” screen right now.">
          Waiting for signal
        </Badge>
      )}
      <WatchButton channelId={c.channel_id} compact onWatch={onWatch} />
    </li>
  );
}

function FeedLine({ e, s, onWatch }: { e: SportsEvent; s: SportsEvent["streams"][number]; onWatch: () => void }) {
  return (
    <li className="flex items-center gap-3 rounded-xl border border-border bg-field px-3 py-2">
      <div className="min-w-0 flex-1">
        <div className="truncate text-sm text-strong">{s.feed || "Main feed"}</div>
        <div className="truncate font-mono text-[11px] text-muted" title="Name exactly as the provider lists it">
          {s.name} · {s.provider_name}
        </div>
      </div>
      <WatchLink
        target={{ kind: "stream", id: s.stream_id, title: s.feed ? `${eventTitle(e)} · ${s.feed}` : eventTitle(e) }}
        onWatch={onWatch}
        className="shrink-0 rounded-full border border-accent-line px-2.5 py-0.5 text-xs font-semibold text-accent-fg hover:bg-accent-soft"
      >
        ▶ Watch
      </WatchLink>
      <AddToMultiview target={{ kind: "stream", id: s.stream_id, title: s.feed ? `${eventTitle(e)} · ${s.feed}` : eventTitle(e) }} />
    </li>
  );
}

/**
 * GameLayout puts a game's details (?game=<id>) beside the page on wide
 * screens, as a column next to the list rather than a window over it; on
 * narrower screens the same id opens the event window.
 */
export function GameLayout({ children }: { children: ReactNode }) {
  const [params, setParams] = useSearchParams();
  const wide = useWide();
  const id = Number(params.get("game")) || null;
  const close = () => {
    const next = new URLSearchParams(params);
    next.delete("game");
    setParams(next);
  };
  let body: ReactNode = children;
  if (id && !wide) {
    body = (
      <>
        {children}
        <EventModal id={id} onClose={close} />
      </>
    );
  } else if (id) {
    body = (
      <div className="grid grid-cols-[minmax(0,1fr)_minmax(420px,520px)] items-start gap-6">
        <div className="min-w-0">{children}</div>
        <EventPane id={id} onClose={close} />
      </div>
    );
  }
  return <PaneContext.Provider value={true}>{body}</PaneContext.Provider>;
}

/** EventPane is the event window's content in a sticky column beside the list. */
function EventPane({ id, onClose }: { id: number; onClose: () => void }) {
  const ev = useSportsEvent(id);
  const spoilerFree = useSpoilerFree();
  const [params, setParams] = useSearchParams();
  const [, setPane] = useDetailsPane();
  const e = ev.data;
  // Escape closes the pane too, unless a window is open over it.
  useEffect(() => {
    const onKey = (k: KeyboardEvent) => {
      if (k.key === "Escape" && !document.querySelector("[data-rw-modal]")) onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });
  const toWindow = () => {
    setPane(false);
    const next = new URLSearchParams(params);
    next.delete("game");
    next.set("event", String(id));
    setParams(next);
  };
  return (
    <aside
      aria-label="Game details"
      className="rw-pop sticky top-6 flex max-h-[calc(100vh-3rem)] flex-col overflow-hidden rounded-2xl border border-[#2a2a30] bg-panel shadow-2xl shadow-black/60"
    >
      <div className="flex items-center justify-between gap-2 border-b border-border px-5 py-3">
        <h2 className="truncate font-display text-base font-bold text-strong">{e ? eventTitle(e) : "Event"}</h2>
        <div className="flex shrink-0 items-center gap-1">
          <button
            type="button"
            onClick={toWindow}
            title="Open game details in a centred window from now on"
            className="rounded-lg px-2 py-1 text-xs text-muted transition-colors hover:bg-panel-hover hover:text-strong"
          >
            Use a window
          </button>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close details"
            className="rounded-lg border border-border bg-field p-1.5 text-muted transition-colors hover:border-accent-line hover:text-strong"
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" aria-hidden="true">
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>
      </div>
      <div className="overflow-y-auto px-5 py-4">
        <ErrorText error={ev.error} />
        {!e && !ev.error && <p className="text-sm text-muted">Loading…</p>}
        {e && <EventDetails key={e.id} e={e} spoilerFree={spoilerFree} onClose={() => undefined} compact />}
      </div>
    </aside>
  );
}

/** EventModal is the event window: details, where to watch, feeds and the race weekend. */
function EventModal({ id, onClose }: { id: number; onClose: () => void }) {
  const ev = useSportsEvent(id);
  const spoilerFree = useSpoilerFree();
  const e = ev.data;
  return (
    <Modal title={e ? eventTitle(e) : "Event"} onClose={onClose} wide>
      <ErrorText error={ev.error} />
      {!e && !ev.error && <p className="text-sm text-muted">Loading…</p>}
      {e && <EventDetails e={e} spoilerFree={spoilerFree} onClose={onClose} />}
    </Modal>
  );
}

function EventDetails({ e, spoilerFree, onClose, compact }: { e: SportsEvent; spoilerFree: boolean; onClose: () => void; compact?: boolean }) {
  const user = useUser();
  const main = mainFeeds(e);
  const alts = alternateFeeds(e);
  const left = countdown(e);
  const when = e.time_tbd
    ? `${new Date(e.start_at).toLocaleDateString(undefined, { weekday: "long", month: "long", day: "numeric" })} · time TBD`
    : formatDateTime(e.start_at);
  return (
    <div className="flex flex-col gap-6">
      <div className={compact ? "flex flex-col gap-3" : "flex flex-wrap items-start gap-6"}>
        <div className="min-w-0 flex-1">
          <Matchup e={e} large />
          <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted">
            <span>{e.league_name}</span>
            <span>{when}</span>
            {left && <span className="text-fg">{left}</span>}
            {(e.venue || e.city) && <span>{[e.venue, e.city, e.country].filter(Boolean).join(", ")}</span>}
            {e.kind === "motorsport" && e.round && <span>Round {e.round}</span>}
          </div>
        </div>
        <div className={compact ? "flex flex-wrap items-center gap-2" : "flex flex-col items-end gap-2"}>
          <StatusBadge e={e} spoilerFree={spoilerFree} />
          <Score e={e} spoilerFree={spoilerFree} />
          <div className={`flex flex-wrap gap-1.5 ${compact ? "" : "justify-end"}`}>
            {e.home && e.away && e.source !== "provider" && (
              <>
                <FollowButton kind="team" id={e.away.id} label={teamName(e.away)} />
                <FollowButton kind="team" id={e.home.id} label={teamName(e.home)} />
              </>
            )}
            <FollowButton kind="league" id={e.league_id} label={e.league_abbreviation || e.league_name} />
          </div>
        </div>
      </div>

      <Section title="Where to watch">
        {e.channels.length === 0 && main.length === 0 ? (
          <p className="rounded-xl border border-dashed border-border px-3 py-3 text-sm text-muted">
            No channel or stream carries this yet. Event channels appear a few hours before the start once a provider lists the
            game.
            {user.role === "admin" && (
              <>
                {" "}
                Streams Riskwatch couldn't match are on the{" "}
                <Link to="/fix" className="underline" onClick={onClose}>
                  Fix
                </Link>{" "}
                page.
              </>
            )}
          </p>
        ) : (
          <ul className="flex flex-col gap-1.5">
            {e.channels.map((c) => (
              <ChannelLine key={c.channel_id} c={c} onWatch={onClose} />
            ))}
            {main.map((s) => (
              <FeedLine key={s.stream_id} e={e} s={s} onWatch={onClose} />
            ))}
          </ul>
        )}
      </Section>

      {alts.length > 0 && (
        <Section title={e.kind === "motorsport" ? "Driver cams, onboards and trackers" : "Other feeds"}>
          <ul className={`grid gap-1.5 ${compact ? "" : "md:grid-cols-2"}`}>
            {alts.map((s) => (
              <FeedLine key={s.stream_id} e={e} s={s} onWatch={onClose} />
            ))}
          </ul>
        </Section>
      )}

      {e.meeting && <WeekendSessions e={e} spoilerFree={spoilerFree} />}
    </div>
  );
}

/** WeekendSessions lists every session of a race weekend (or golf rounds of one event). */
function WeekendSessions({ e, spoilerFree }: { e: SportsEvent; spoilerFree: boolean }) {
  const open = useOpenGame();
  const start = new Date(e.start_at).getTime();
  const day = 86_400_000;
  const list = useSportsEvents({
    meeting_of: e.id,
    from: new Date(start - 7 * day).toISOString(),
    to: new Date(start + 7 * day).toISOString(),
    limit: 50,
  });
  const items = list.data?.items ?? [];
  if (items.length <= 1) return null;
  return (
    <Section title={`${e.meeting} sessions`}>
      <ErrorText error={list.error} />
      <ul className="flex flex-col divide-y divide-border overflow-hidden rounded-xl border border-border">
        {items.map((s) => (
          <li
            key={s.id}
            className={`flex cursor-pointer items-center gap-3 px-3 py-2 ${s.id === e.id ? "bg-accent-soft" : "hover:bg-panel-hover"}`}
            onClick={() => open(s.id)}
          >
            <span className="w-40 shrink-0 text-sm tabular-nums text-muted">
              {new Date(s.start_at).toLocaleString(undefined, {
                weekday: "short",
                ...(s.time_tbd ? { month: "short", day: "numeric" } : { hour: "numeric", minute: "2-digit" }),
              })}
            </span>
            <span className="min-w-0 flex-1 truncate text-sm font-medium text-strong">{s.session_label || s.name}</span>
            <StatusBadge e={s} spoilerFree={spoilerFree} />
            <QuickWatch e={s} />
          </li>
        ))}
      </ul>
    </Section>
  );
}

/** NoLeagues is the empty state when nothing is followed by the server yet. */
export function NoLeagues() {
  const user = useUser();
  return (
    <Empty>
      Riskwatch doesn't follow any leagues yet.{" "}
      {user.role === "admin" ? (
        <Link to="/sports/leagues" className="underline">
          Add some
        </Link>
      ) : (
        "Ask an admin to add some."
      )}
    </Empty>
  );
}
