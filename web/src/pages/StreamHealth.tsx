import { useState } from "react";
import {
  useDeleteWaitingScreen,
  useProviders,
  useResetStreamHealth,
  useSetWaitingScreenIgnored,
  useStreamChecks,
  useStreamHealth,
  useUpdateStreamCheckSettings,
  useWaitingScreens,
} from "../api/queries";
import type { StreamCheck, StreamHealth, WaitingScreen } from "../api/types";
import { CheckBadge, HealthBadge, QualityBadge } from "../components/HealthBadge";
import { Badge, Button, Card, Checkbox, Empty, ErrorText, PageHeader, Select } from "../components/ui";
import { checkDetail } from "../lib/checks";
import { healthDetail, problemLabel } from "../lib/health";
import { qualityDetail } from "../lib/quality";
import { relativeTime } from "../lib/time";

const PAGE = 100;

export default function StreamHealthPage() {
  const [providerId, setProviderId] = useState(0);
  const [sort, setSort] = useState<"worst" | "best">("worst");
  const [offset, setOffset] = useState(0);
  const providers = useProviders();
  const list = useStreamHealth({ provider_id: providerId || undefined, sort, limit: PAGE, offset });
  const items = list.data?.items ?? [];
  const total = list.data?.total ?? 0;
  return (
    <section>
      <PageHeader
        title="Stream health"
        subtitle="How reliably each provider stream has played: failed starts, stalls, drops and time to start. Recent days count most. Channels try the most reliable streams first unless set to their listed order; among equally reliable ones, the better picture (1080p60, 720p30, ...) goes first."
        actions={
          <>
            <Select value={providerId} onChange={(e) => (setProviderId(Number(e.target.value)), setOffset(0))} aria-label="Provider">
              <option value={0}>All providers</option>
              {providers.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </Select>
            <Select value={sort} onChange={(e) => (setSort(e.target.value as "worst" | "best"), setOffset(0))} aria-label="Sort">
              <option value="worst">Least reliable first</option>
              <option value="best">Most reliable first</option>
            </Select>
          </>
        }
      />
      <WrongGameChecks />
      <WaitingScreens />
      <ErrorText error={list.error} />
      {items.length === 0 && !list.isPending ? (
        <Empty>No stream has played yet. Scores appear here once people watch.</Empty>
      ) : (
        <div className="overflow-hidden rounded-lg border border-border">
          <table className="w-full text-sm">
            <thead className="bg-panel text-left text-[11px] uppercase tracking-wide text-muted">
              <tr>
                <th className="w-16 px-3 py-2">Score</th>
                <th className="px-2 py-2">Stream</th>
                <th className="px-2 py-2">Recent problems</th>
                <th className="px-2 py-2">Last problem</th>
                <th className="px-2 py-2">Last played</th>
                <th className="px-2 py-2" />
              </tr>
            </thead>
            <tbody>
              {items.map((s) => (
                <Row key={s.stream_id} s={s} />
              ))}
            </tbody>
          </table>
        </div>
      )}
      {total > PAGE && (
        <div className="mt-3 flex items-center gap-2 text-sm text-muted">
          <Button disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>
            ← Prev
          </Button>
          {offset + 1}–{Math.min(offset + PAGE, total)} of {total.toLocaleString()}
          <Button disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}>
            Next →
          </Button>
        </div>
      )}
    </section>
  );
}

function Row({ s }: { s: StreamHealth }) {
  const reset = useResetStreamHealth();
  const h = s.health;
  return (
    <tr className="border-t border-border align-top">
      <td className="px-3 py-2">
        <HealthBadge score={h} />
      </td>
      <td className="px-2 py-2">
        <div className="flex items-center gap-1.5">
          <span className="truncate">{s.stream_name}</span>
          <QualityBadge quality={s.quality} />
        </div>
        <div className="truncate text-xs text-muted">
          {s.provider_name} · {s.group_title || "no group"}
          {s.channels > 0 ? ` · in ${s.channels} channel${s.channels > 1 ? "s" : ""}` : " · not in a channel"}
          {s.removed && " · no longer listed"}
          {s.quality && ` · ${qualityDetail(s.quality)}`}
        </div>
      </td>
      <td className="px-2 py-2 text-muted">{healthDetail(h)}</td>
      <td className="px-2 py-2 text-muted">{h.last_problem ? `${problemLabel(h.last_problem)}, ${relativeTime(h.last_problem_at)}` : "—"}</td>
      <td className="px-2 py-2 text-muted">{relativeTime(h.last_played_at)}</td>
      <td className="px-2 py-2 text-right">
        <Button variant="ghost" disabled={reset.isPending} onClick={() => reset.mutate(s.stream_id)} title="Forget this stream's history, for example after the provider fixed it">
          Reset
        </Button>
      </td>
    </tr>
  );
}

/** WrongGameChecks: caption-check settings and the latest checks of event channels' streams. */
function WrongGameChecks() {
  const [all, setAll] = useState(false);
  const checks = useStreamChecks({ limit: all ? 200 : 8 });
  const save = useUpdateStreamCheckSettings();
  const set = checks.data?.settings;
  const running = new Set(checks.data?.running ?? []);
  const items = checks.data?.items ?? [];
  const total = checks.data?.total ?? 0;
  return (
    <Card title="Wrong-game checks" className="mb-4">
      <p className="mb-3 text-sm text-muted">
        While a game is on, each stream of its event channel is checked about every 20 minutes: its closed captions are read for a minute and the team,
        city and player names are compared with the game it&apos;s labelled with and every other game on. A stream naming another game goes last in
        failover and shows on the Fix page. Streams without captions stay &ldquo;unknown&rdquo;, never &ldquo;wrong&rdquo;.
      </p>
      {set && (
        <div className="mb-3 flex flex-wrap gap-x-6 gap-y-2">
          <Checkbox label="Check streams" checked={set.enabled} onChange={(v) => save.mutate({ enabled: v })} />
          <Checkbox
            label="Open a stream on a free provider connection (given up as soon as someone needs it). Also measures the picture of streams nobody has played."
            checked={set.open_streams}
            onChange={(v) => save.mutate({ open_streams: v })}
          />
        </div>
      )}
      {set && !set.open_streams && set.enabled && (
        <p className="mb-3 text-xs text-muted">Only streams someone is already watching are checked.</p>
      )}
      <ErrorText error={checks.error ?? save.error} />
      {items.length === 0 ? (
        <p className="text-sm text-muted">No checks yet. They start once an event channel&apos;s game is on.</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border text-sm">
          {items.map((c) => (
            <CheckRow key={c.stream_id} c={c} running={running.has(c.stream_id)} />
          ))}
        </ul>
      )}
      {total > 8 && (
        <Button variant="ghost" className="mt-2" onClick={() => setAll(!all)}>
          {all ? "Show fewer" : `Show all ${total}`}
        </Button>
      )}
    </Card>
  );
}

function CheckRow({ c, running }: { c: StreamCheck; running: boolean }) {
  return (
    <li className="flex items-center gap-2 py-1.5">
      <CheckBadge check={c} />
      <div className="min-w-0 flex-1">
        <div className="truncate">
          {c.channel_name || c.event_title} <span className="text-xs text-muted">· {c.stream_name} · {c.provider_name}</span>
        </div>
        <div className="truncate text-xs text-muted" title={checkDetail(c)}>
          {running ? "Checking now…" : checkDetail(c)}
        </div>
      </div>
    </li>
  );
}

/** WaitingScreens: the providers' "waiting for the live signal" pictures Riskwatch has learned. */
function WaitingScreens() {
  const [all, setAll] = useState(false);
  const list = useWaitingScreens();
  const ignore = useSetWaitingScreenIgnored();
  const del = useDeleteWaitingScreen();
  const items = list.data?.items ?? [];
  const shown = all ? items : items.slice(0, 6);
  return (
    <Card title="Waiting screens" className="mb-4">
      <p className="mb-3 text-sm text-muted">
        Before a game (and sometimes during it) a provider may loop a still &ldquo;waiting for the live signal&rdquo; picture on its feed. A stream showing
        one is left for the channel&apos;s next stream, looked at again every few minutes, and tried after the others. Riskwatch learns these pictures when
        the same one shows up on several streams, or when a still picture lasts 30 seconds; admins can also mark one from the player&apos;s{" "}
        <span className="text-strong">Waiting screen?</span> link.
      </p>
      <ErrorText error={list.error ?? ignore.error ?? del.error} />
      {items.length === 0 ? (
        <p className="text-sm text-muted">None learned yet.</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border text-sm">
          {shown.map((p) => (
            <WaitingRow key={p.id} p={p} onIgnore={(v) => ignore.mutate({ id: p.id, ignored: v })} onDelete={() => del.mutate(p.id)} />
          ))}
        </ul>
      )}
      {items.length > 6 && (
        <Button variant="ghost" className="mt-2" onClick={() => setAll(!all)}>
          {all ? "Show fewer" : `Show all ${items.length}`}
        </Button>
      )}
    </Card>
  );
}

function WaitingRow({ p, onIgnore, onDelete }: { p: WaitingScreen; onIgnore: (v: boolean) => void; onDelete: () => void }) {
  return (
    <li className={`flex items-center gap-2 py-1.5 ${p.ignored ? "opacity-60" : ""}`}>
      <Badge tone={p.ignored ? "muted" : "warn"}>{p.kind === "picture" ? "picture" : "still picture shape"}</Badge>
      <div className="min-w-0 flex-1">
        <div className="truncate">{p.label}</div>
        <div className="truncate text-xs text-muted">
          {p.origin === "manual" ? "Marked by hand" : `Seen on ${p.streams} streams`}
          {p.example && ` · e.g. ${p.example}`} · learned {relativeTime(p.learned_at)}
          {p.last_seen_at && ` · last seen ${relativeTime(p.last_seen_at)}`}
          {p.ignored && " · dismissed: never treated as a waiting screen"}
        </div>
      </div>
      <Button variant="ghost" onClick={() => onIgnore(!p.ignored)} title={p.ignored ? "Treat it as a waiting screen again" : "It isn't a waiting screen: never treat it as one"}>
        {p.ignored ? "Restore" : "Not a waiting screen"}
      </Button>
      <Button variant="ghost" onClick={onDelete} title="Forget it (it may be learned again)">
        Forget
      </Button>
    </li>
  );
}
