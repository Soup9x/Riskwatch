import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useDashboard, useKickViewer, useStreamHealth, useTranscode, useUpdateStatus } from "../api/queries";
import type { ActiveStream, Dashboard, RwEvent, SportsEvent } from "../api/types";
import { Badge, Button, Card, Chip, Empty, ErrorText, LiveBadge, PageHeader, Toggle } from "../components/ui";
import { formatBytes, formatDuration, sinceSeconds } from "../lib/format";
import { eventTitle, isLive, isWatchable, leagueLabel, startLabel } from "../lib/sports";
import { useLiveNow, useOpenEvent } from "../lib/sportsHooks";
import { formatDateTime, relativeTime } from "../lib/time";
import { useMinute } from "../lib/useMinute";
import { idleReason, outputLabel, sortStreams, watcherNames, watchersOf } from "../lib/nowPlaying";

/** useNow ticks every second so durations stay live between polls. */
function useNow() {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 1000);
    return () => clearInterval(t);
  }, []);
  return now;
}

const DAY = 86_400_000;

export default function DashboardPage() {
  const d = useDashboard();
  const now = useNow();
  const c = d.data?.counts;
  return (
    <section className="@container flex flex-col gap-4">
      <PageHeader
        title="Dashboard"
        subtitle="What's playing, how your sources are doing and what happened lately. Updates every 5 seconds."
      />
      <ErrorText error={d.error} />
      {d.data && c && <Tiles d={d.data} />}
      <div className="grid items-start gap-4 @5xl:grid-cols-3">
        <div className="flex min-w-0 flex-col gap-4 @5xl:col-span-2">
          <NowPlaying streams={d.data?.streams} now={now} />
          <Activity events={d.data?.events} />
        </div>
        <div className="flex min-w-0 flex-col gap-4">
          <Providers d={d.data} />
          <Guides d={d.data} />
          <TodayGames />
          <Unreliable />
        </div>
      </div>
    </section>
  );
}

// ---- Status tiles ----

function Tiles({ d }: { d: Dashboard }) {
  const c = d.counts;
  const { all } = useLiveNow();
  const update = useUpdateStatus(false);
  const now = useMinute();
  const nowMs = now.getTime();
  const liveGames = all.filter((e) => isLive(e)).length;
  const endOfDay = new Date(now);
  endOfDay.setHours(24, 0, 0, 0);
  const laterToday = all.filter((e) => !isLive(e) && new Date(e.start_at).getTime() > nowMs && new Date(e.start_at) < endOfDay).length;
  const providerErrors = d.providers.filter((p) => p.enabled && p.last_error).length;
  const streams = d.providers.reduce((n, p) => n + p.streams, 0);
  const staleGuides = d.guides.filter((g) => g.enabled && (g.last_error || !g.guide_end || new Date(g.guide_end).getTime() < nowMs + DAY)).length;
  return (
    <div className="grid grid-cols-2 gap-3 @xl:grid-cols-3 @4xl:grid-cols-4 @[90rem]:grid-cols-7">
      <Tile to="#now-playing" label="Watching now" value={c.viewers} live={c.viewers > 0} sub={watchingSub(d.streams)} />
      <Tile to="/" label="Live games" value={liveGames} live={liveGames > 0} sub={`${laterToday} more later today`} />
      <Tile to="/channels?state=live" label="Event channels on air" value={c.event_channels} sub={`${c.enabled_channels} of ${c.channels} channels on`} />
      <Tile
        to="/fix"
        label="To fix"
        value={c.open_issues}
        tone={c.open_issues > 0 ? "warn" : "ok"}
        sub={c.open_issues > 0 ? "listings need a look" : "nothing waiting"}
      />
      <Tile
        to="/providers"
        label="Providers"
        value={c.providers}
        tone={providerErrors > 0 ? "warn" : undefined}
        sub={providerErrors > 0 ? `${providerErrors} with errors` : `${streams.toLocaleString()} streams`}
      />
      <Tile
        to="/guide/sources"
        label="Guide sources"
        value={c.guide_sources}
        tone={staleGuides > 0 ? "warn" : undefined}
        sub={staleGuides > 0 ? `${staleGuides} ${staleGuides === 1 ? "needs" : "need"} attention` : "all current"}
      />
      <Tile
        to="/system/updates"
        label="Riskwatch"
        value={update.data?.update_available ? "Update" : "Current"}
        tone={update.data?.update_available ? "warn" : undefined}
        sub={update.data?.update_available ? "a new version is ready" : `${c.users} ${c.users === 1 ? "user" : "users"}`}
      />
    </div>
  );
}

function watchingSub(streams: ActiveStream[]): string {
  const names = watcherNames(streams);
  if (names.length > 0) return names.join(", ");
  return `${streams.length} ${streams.length === 1 ? "channel" : "channels"} open`;
}

function Tile({
  to,
  label,
  value,
  sub,
  live,
  tone,
}: {
  to: string;
  label: string;
  value: number | string;
  sub?: ReactNode;
  live?: boolean;
  tone?: "warn" | "ok";
}) {
  const color = live ? "text-live" : tone === "warn" ? "text-warn" : tone === "ok" ? "text-ok" : "text-strong";
  const body = (
    <>
      <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted">
        {live && <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-live" />}
        {label}
      </div>
      <div className={`mt-1 font-display text-2xl font-bold tabular-nums ${color}`}>{value}</div>
      {sub && <div className="mt-0.5 truncate text-xs text-muted">{sub}</div>}
    </>
  );
  const cls = "block rounded-2xl border border-border bg-panel px-4 py-3 transition-colors hover:border-raised-line hover:bg-panel-hover";
  return to.startsWith("#") ? (
    <a href={to} className={cls}>
      {body}
    </a>
  ) : (
    <Link to={to} className={cls}>
      {body}
    </Link>
  );
}

// ---- Now playing ----

function NowPlaying({ streams, now }: { streams?: ActiveStream[]; now: Date }) {
  const tc = useTranscode();
  const t = tc.data;
  const sorted = useMemo(() => (streams ? sortStreams(streams) : undefined), [streams]);
  return (
    <div id="now-playing">
      <Card
        title="Now playing"
        actions={
          t && t.ffmpeg.available ? (
            <span className="text-xs tabular-nums text-muted" title="FFmpeg conversions running / allowed">
              Transcoding {t.active}/{t.max_sessions || "∞"}
            </span>
          ) : null
        }
      >
        {streams?.length === 0 && <Empty>Nothing is playing.</Empty>}
        <div className="grid gap-3 @[90rem]:grid-cols-2">
          {sorted?.map((s) => <StreamRow key={`${s.channel_id}-${s.preset}`} s={s} all={sorted} now={now} />)}
        </div>
      </Card>
    </div>
  );
}

function StreamRow({ s, all, now }: { s: ActiveStream; all: ActiveStream[]; now: Date }) {
  const kick = useKickViewer();
  const watchers = watchersOf(s, all);
  const names = [...new Set(watchers.map((w) => w.viewer.username))];
  const check = s.checks.length > 0;
  return (
    <div className="min-w-0 rounded-xl border border-border bg-surface p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            {watchers.length > 0 && <span className="h-2 w-2 shrink-0 rounded-full bg-live" />}
            <span className="truncate font-medium text-strong">{s.channel_name}</span>
            {s.preset && <Badge title="Converted by FFmpeg">{s.preset}</Badge>}
            {watchers.length === 0 && (
              <Badge title={idleReason(s)}>{check ? "background check" : "idle"}</Badge>
            )}
            {s.failovers > 0 && <Badge tone="warn">{s.failovers} failover{s.failovers === 1 ? "" : "s"}</Badge>}
          </div>
          <div className="truncate text-xs text-muted" title="Provider and its raw stream name">
            {s.provider_name} · {s.stream_name}
          </div>
        </div>
        <div className="text-right text-xs tabular-nums text-muted">
          {formatDuration(sinceSeconds(s.started_at, now))} · {formatBytes(s.bytes_in)} in
        </div>
      </div>
      <div className="mt-2 border-t border-border pt-2">
        {watchers.length === 0 ? (
          <p className="text-xs text-muted">{idleReason(s)}</p>
        ) : (
          <>
            <div className="mb-1 text-xs text-muted">
              Watching: <span className="font-medium text-fg">{names.join(", ")}</span>
            </div>
            <ul className="flex flex-col gap-2">
              {watchers.map(({ viewer: v, through }) => (
                <li key={v.id} className="flex items-center justify-between gap-2 text-xs">
                  <div className="min-w-0" title={v.user_agent}>
                    <div className="truncate">
                      <span className="font-medium text-fg">{v.username}</span>
                      <span className="text-muted"> · {v.device}</span>
                    </div>
                    <div className="truncate text-muted">
                      {outputLabel(v.output)}
                      {through ? ` through ${through}` : ""} · {v.client_ip} · {formatDuration(sinceSeconds(v.started_at, now))} ·{" "}
                      {formatBytes(v.bytes_out)}
                    </div>
                  </div>
                  <Button variant="ghost" onClick={() => kick.mutate(v.id)} title="Disconnect this viewer">
                    Stop
                  </Button>
                </li>
              ))}
            </ul>
            {check && <p className="mt-1 text-xs text-muted">Also read by a {s.checks.join(" and ")}.</p>}
          </>
        )}
      </div>
    </div>
  );
}

// ---- Side column ----

function Providers({ d }: { d?: Dashboard }) {
  const nowMs = useMinute().getTime();
  return (
    <Card
      title="Providers"
      actions={
        <Link to="/providers" className="text-xs text-muted hover:text-fg">
          Manage
        </Link>
      }
    >
      {d?.providers.length === 0 && <Empty>No providers.</Empty>}
      <ul className="flex flex-col gap-4">
        {d?.providers.map((p) => {
          const pct = p.max_connections > 0 ? Math.min(1, p.in_use / p.max_connections) : 0;
          const expiresSoon = p.account_expires_at && new Date(p.account_expires_at).getTime() < nowMs + 14 * DAY;
          return (
            <li key={p.id} className="text-sm">
              <div className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-2 truncate font-medium text-strong">
                  {p.name} {!p.enabled && <Badge>disabled</Badge>}
                </span>
                <span className="tabular-nums text-muted" title="Connections in use / allowed">
                  {p.in_use} / {p.max_connections || "∞"}
                </span>
              </div>
              {p.max_connections > 0 && (
                <div className="mt-1 h-1.5 rounded bg-panel-hover">
                  <div className={`h-1.5 rounded ${pct >= 1 ? "bg-warn" : "bg-ok"}`} style={{ width: `${pct * 100}%` }} />
                </div>
              )}
              <div className="mt-1 flex flex-wrap gap-x-3 text-xs text-muted">
                <span>{p.streams.toLocaleString()} streams</span>
                <span title={formatDateTime(p.last_success_at)}>refreshed {relativeTime(p.last_success_at)}</span>
                {p.account_expires_at && (
                  <span className={expiresSoon ? "text-warn" : ""} title={formatDateTime(p.account_expires_at)}>
                    account ends {relativeTime(p.account_expires_at)}
                  </span>
                )}
              </div>
              {p.last_error && (
                <div className="mt-1 truncate text-xs text-warn" title={p.last_error}>
                  {p.last_error}
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

function Guides({ d }: { d?: Dashboard }) {
  const now = useMinute().getTime();
  if (!d || d.guides.length === 0) return null;
  return (
    <Card
      title="Guide"
      actions={
        <Link to="/guide/sources" className="text-xs text-muted hover:text-fg">
          Manage
        </Link>
      }
    >
      <ul className="flex flex-col gap-3">
        {d.guides.map((g) => {
          const end = g.guide_end ? new Date(g.guide_end).getTime() : 0;
          const short = g.enabled && end < now + DAY;
          return (
            <li key={g.id} className="text-sm">
              <div className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-2 truncate font-medium text-strong">
                  {g.name} {!g.enabled && <Badge>disabled</Badge>}
                </span>
                <span className={`shrink-0 text-xs tabular-nums ${short ? "text-warn" : "text-muted"}`} title="Last programme in the guide">
                  {g.guide_end ? `to ${new Date(g.guide_end).toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric" })}` : "empty"}
                </span>
              </div>
              <div className="mt-0.5 flex flex-wrap gap-x-3 text-xs text-muted">
                <span>{g.channel_count.toLocaleString()} channels</span>
                <span>{g.programme_count.toLocaleString()} programmes</span>
                <span title={formatDateTime(g.last_success_at)}>imported {relativeTime(g.last_success_at)}</span>
              </div>
              {g.last_error && (
                <div className="mt-1 truncate text-xs text-warn" title={g.last_error}>
                  {g.last_error}
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

/** TodayGames: what's live and the next few games that something carries. */
function TodayGames() {
  const { all } = useLiveNow();
  const open = useOpenEvent();
  const nowMs = useMinute().getTime();
  const games = useMemo(() => {
    const live = all.filter((e) => isLive(e) && isWatchable(e));
    const next = all.filter((e) => !isLive(e) && isWatchable(e) && new Date(e.start_at).getTime() > nowMs).slice(0, Math.max(0, 6 - live.length));
    return [...live.slice(0, 6), ...next];
  }, [all, nowMs]);
  if (games.length === 0) return null;
  return (
    <Card
      title="Games on your channels"
      actions={
        <Link to="/" className="text-xs text-muted hover:text-fg">
          Live Events
        </Link>
      }
    >
      <ul className="-mx-5 -my-2 divide-y divide-border">
        {games.map((e) => (
          <GameLine key={e.id} e={e} onOpen={open} />
        ))}
      </ul>
    </Card>
  );
}

function GameLine({ e, onOpen }: { e: SportsEvent; onOpen: (id: number) => void }) {
  const live = isLive(e);
  return (
    <li>
      <button type="button" onClick={() => onOpen(e.id)} className="flex w-full items-center gap-3 px-5 py-2 text-left text-sm hover:bg-panel-hover">
        <span className="w-16 shrink-0 text-xs tabular-nums text-muted">{live ? <LiveBadge /> : startLabel(e)}</span>
        <span className="min-w-0 flex-1 truncate text-strong">{eventTitle(e)}</span>
        <span className="shrink-0 text-xs text-muted">{leagueLabel(e)}</span>
      </button>
    </li>
  );
}

/** Unreliable: the worst-rated streams from Stream health (rated ones under 60). */
function Unreliable() {
  const h = useStreamHealth({ sort: "worst", limit: 5 });
  const items = (h.data?.items ?? []).filter((s) => s.health.rated && s.health.score < 60);
  if (items.length === 0) return null;
  return (
    <Card
      title="Least reliable streams"
      actions={
        <Link to="/stream-health" className="text-xs text-muted hover:text-fg">
          Stream health
        </Link>
      }
    >
      <ul className="flex flex-col gap-2">
        {items.map((s) => (
          <li key={s.stream_id} className="flex items-center gap-3 text-sm">
            <span className="w-8 shrink-0 text-right font-semibold tabular-nums text-warn">{Math.round(s.health.score)}</span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-strong">{s.stream_name}</span>
              <span className="block truncate text-xs text-muted">
                {s.provider_name}
                {s.health.last_problem && ` · last ${s.health.last_problem} ${relativeTime(s.health.last_problem_at)}`}
              </span>
            </span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

// ---- Recent activity ----

const PAGE = 15;
const levelTone = { info: "muted", warn: "warn", error: "bad" } as const;
type LevelFilter = "all" | "warn" | "error";

/** area groups event types for the chips: "stream.failover" -> "stream". */
function area(e: RwEvent): string {
  return e.type.split(".")[0] ?? e.type;
}

function Activity({ events }: { events?: RwEvent[] }) {
  const [level, setLevel] = useState<LevelFilter>("all");
  const [areas, setAreas] = useState<string[]>([]);
  const [shown, setShown] = useState(PAGE);
  const list = useMemo(() => events ?? [], [events]);
  const byLevel = list.filter((e) => level === "all" || (level === "warn" ? e.level !== "info" : e.level === "error"));
  const areaCounts = useMemo(() => {
    const m = new Map<string, number>();
    for (const e of byLevel) m.set(area(e), (m.get(area(e)) ?? 0) + 1);
    return [...m.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  }, [byLevel]);
  const filtered = areas.length ? byLevel.filter((e) => areas.includes(area(e))) : byLevel;
  const page = filtered.slice(0, shown);
  const toggle = (a: string) => setAreas((p) => (p.includes(a) ? p.filter((x) => x !== a) : [...p, a]));
  const warnCount = list.filter((e) => e.level !== "info").length;
  return (
    <Card
      title={
        <span>
          Recent activity
          {warnCount > 0 && (
            <span className="ml-2 text-xs font-normal text-warn">
              {warnCount} warning{warnCount === 1 ? "" : "s"}
            </span>
          )}
        </span>
      }
      actions={
        <Toggle<LevelFilter>
          options={[
            { v: "all", label: "All" },
            { v: "warn", label: "Warnings" },
            { v: "error", label: "Errors" },
          ]}
          value={level}
          onChange={(v) => {
            setLevel(v);
            setShown(PAGE);
          }}
        />
      }
    >
      {areaCounts.length > 1 && (
        <div className="mb-3 flex flex-wrap gap-1.5">
          {areaCounts.map(([a, n]) => (
            <Chip key={a} on={areas.includes(a)} onClick={() => toggle(a)}>
              {a}
              <span className="text-xs tabular-nums text-muted">{n}</span>
            </Chip>
          ))}
        </div>
      )}
      {list.length === 0 && <Empty>No activity since the server started.</Empty>}
      {list.length > 0 && filtered.length === 0 && <Empty>Nothing matches.</Empty>}
      <ul className="max-h-[32rem] divide-y divide-border overflow-y-auto">
        {page.map((e) => (
          <EventLine key={e.id} e={e} />
        ))}
      </ul>
      {filtered.length > PAGE && (
        <div className="mt-2 flex items-center gap-3 text-xs text-muted">
          <span className="tabular-nums">
            {Math.min(shown, filtered.length)} of {filtered.length}
          </span>
          {shown < filtered.length && (
            <button type="button" className="hover:text-fg" onClick={() => setShown(shown + PAGE)}>
              Show more
            </button>
          )}
          {shown > PAGE && (
            <button type="button" className="hover:text-fg" onClick={() => setShown(PAGE)}>
              Show fewer
            </button>
          )}
        </div>
      )}
    </Card>
  );
}

function EventLine({ e }: { e: RwEvent }) {
  return (
    <li className="flex items-start gap-3 py-1.5 text-sm">
      <span className="w-20 shrink-0 text-xs text-muted" title={new Date(e.time).toLocaleString()}>
        {relativeTime(e.time)}
      </span>
      <Badge tone={levelTone[e.level]}>{e.type}</Badge>
      <span className="min-w-0 flex-1">{e.message}</span>
    </li>
  );
}
