import { useEffect, useState } from "react";
import { useDashboard, useKickViewer } from "../api/queries";
import type { ActiveStream, RwEvent } from "../api/types";
import { Badge, Button, Card, Empty, ErrorText, PageHeader } from "../components/ui";
import { formatBytes, formatDuration, sinceSeconds } from "../lib/format";
import { relativeTime } from "../lib/time";

/** useNow ticks every second so durations stay live between polls. */
function useNow() {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 1000);
    return () => clearInterval(t);
  }, []);
  return now;
}

export default function DashboardPage() {
  const d = useDashboard();
  const now = useNow();
  const c = d.data?.counts;
  return (
    <section className="flex flex-col gap-4">
      <PageHeader title="Dashboard" subtitle="Live streams, provider connections and recent activity. Updates every 5 seconds." />
      <ErrorText error={d.error} />
      {c && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
          <Stat label="Watching now" value={c.viewers} live={c.viewers > 0} />
          <Stat label="Streams" value={d.data?.streams.length ?? 0} />
          <Stat label="Channels" value={`${c.enabled_channels}/${c.channels}`} />
          <Stat label="Providers" value={c.providers} />
          <Stat label="Guide sources" value={c.guide_sources} />
          <Stat label="Users" value={c.users} />
        </div>
      )}
      <div className="grid gap-4 xl:grid-cols-3">
        <Card title="Now playing" className="xl:col-span-2">
          {d.data?.streams.length === 0 && <Empty>Nothing is playing.</Empty>}
          <div className="flex flex-col gap-3">
            {d.data?.streams.map((s) => <StreamRow key={s.channel_id} s={s} now={now} />)}
          </div>
        </Card>
        <Card title="Provider connections">
          {d.data?.providers.length === 0 && <Empty>No providers.</Empty>}
          <ul className="flex flex-col gap-3">
            {d.data?.providers.map((p) => {
              const pct = p.max_connections > 0 ? Math.min(1, p.in_use / p.max_connections) : 0;
              return (
                <li key={p.id} className="text-sm">
                  <div className="flex items-center justify-between gap-2">
                    <span className="truncate font-medium">
                      {p.name} {!p.enabled && <Badge>disabled</Badge>}
                    </span>
                    <span className="tabular-nums text-muted">
                      {p.in_use} / {p.max_connections || "∞"}
                    </span>
                  </div>
                  {p.max_connections > 0 && (
                    <div className="mt-1 h-1.5 rounded bg-panel-hover">
                      <div className={`h-1.5 rounded ${pct >= 1 ? "bg-live" : "bg-ok"}`} style={{ width: `${pct * 100}%` }} />
                    </div>
                  )}
                  {p.last_error && <div className="mt-1 truncate text-xs text-warn" title={p.last_error}>{p.last_error}</div>}
                </li>
              );
            })}
          </ul>
        </Card>
      </div>
      <Card title="Recent activity">
        {d.data?.events.length === 0 && <Empty>No activity since the server started.</Empty>}
        <ul className="divide-y divide-border">
          {d.data?.events.map((e) => <EventRow key={e.id} e={e} />)}
        </ul>
      </Card>
    </section>
  );
}

function Stat({ label, value, live }: { label: string; value: number | string; live?: boolean }) {
  return (
    <div className="rounded-2xl border border-border bg-panel px-4 py-3">
      <div className="text-xs uppercase tracking-wide text-muted">{label}</div>
      <div className={`mt-1 text-2xl font-semibold tabular-nums ${live ? "text-live" : ""}`}>{value}</div>
    </div>
  );
}

function StreamRow({ s, now }: { s: ActiveStream; now: Date }) {
  const kick = useKickViewer();
  return (
    <div className="rounded-md border border-border bg-surface p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            {!s.lingering && <span className="h-2 w-2 rounded-full bg-live" />}
            <span className="truncate font-medium">{s.channel_name}</span>
            {s.preset && <Badge title="Converted by FFmpeg">{s.preset}</Badge>}
            {s.lingering && <Badge title="No viewers; kept open briefly so a quick reconnect is instant.">idle</Badge>}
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
      {s.viewers.length > 0 && (
        <ul className="mt-2 flex flex-col gap-1">
          {s.viewers.map((v) => (
            <li key={v.id} className="flex items-center justify-between gap-2 text-xs">
              <span className="min-w-0 truncate">
                <span className="font-medium text-fg">{v.username}</span>{" "}
                <span className="text-muted" title={v.user_agent}>
                  via {v.output === "browser" ? "web player" : v.output} from {v.client_ip} · {formatDuration(sinceSeconds(v.started_at, now))} · {formatBytes(v.bytes_out)}
                </span>
              </span>
              <Button variant="ghost" onClick={() => kick.mutate(v.id)} title="Disconnect this viewer">
                Stop
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

const levelTone = { info: "muted", warn: "warn", error: "bad" } as const;

function EventRow({ e }: { e: RwEvent }) {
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
