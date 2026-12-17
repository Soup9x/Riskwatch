import { useMemo, useState } from "react";
import { Link } from "react-router";
import {
  useAutoIssues,
  useBulkIssues,
  useDismissIssue,
  useLinkSuggested,
  useRecheckStream,
  useRunAuto,
  useSetEventLink,
  useSetStreamCheckIgnored,
  useSportsEvents,
  useStreamChecks,
} from "../api/queries";
import type { AutoIssue, AutoIssueKind, AutoMatch, StreamCheck } from "../api/types";
import { Badge, Button, Empty, ErrorText, Input, PageHeader, SectionToggle, Toggle } from "../components/ui";
import { confidenceTone, groupIssues, issueLabel, type IssueGroup } from "../lib/auto";
import { toggled, useStoredView } from "../lib/useStored";
import { useDebounced } from "../lib/useDebounced";
import { formatDateTime, relativeTime } from "../lib/time";

const tabs: { v: "" | AutoIssueKind; label: string }[] = [
  { v: "", label: "All" },
  { v: "unmatched_event", label: issueLabel.unmatched_event },
  { v: "low_confidence", label: issueLabel.low_confidence },
  { v: "no_guide", label: issueLabel.no_guide },
];

/** BulkActions: link every suggestion at once, or match again now. */
function BulkActions() {
  const link = useLinkSuggested();
  const run = useRunAuto();
  const [min, setMin] = useState(0.6);
  return (
    <div className="flex flex-col items-end gap-1">
      <div className="flex flex-wrap items-center gap-2">
        <Button disabled={run.isPending} onClick={() => run.mutate()} title="Match every stream again now">
          {run.isPending ? "Matching…" : "Re-check now"}
        </Button>
        <select
          value={min}
          onChange={(e) => setMin(Number(e.target.value))}
          className="rounded-lg border border-border bg-field px-2 py-1.5 text-sm text-fg"
          title="Lowest confidence to accept"
        >
          {[0.5, 0.6, 0.7, 0.8].map((v) => (
            <option key={v} value={v}>
              {Math.round(v * 100)}% or better
            </option>
          ))}
        </select>
        <Button variant="primary" disabled={link.isPending} onClick={() => link.mutate(min)}>
          {link.isPending ? "Linking…" : "Link all suggested"}
        </Button>
      </div>
      {link.data && (
        <p className="text-xs text-muted">
          Linked {link.data.linked}; {link.data.skipped} had no suggestion that good and are left for you.
        </p>
      )}
      <ErrorText error={link.error ?? run.error} />
    </div>
  );
}

/** The page's layout choices, remembered between visits. */
type FixView = { byLeague: boolean; collapsed: string[] };

/** FixPage lists what automatic channels could not sort out on their own, grouped by league. */
export default function FixPage() {
  const [kind, setKind] = useState<"" | AutoIssueKind>("");
  const [dismissed, setDismissed] = useState(false);
  const [view, setView] = useStoredView<FixView>("riskwatch.fix.view", { byLeague: true, collapsed: [] });
  const issues = useAutoIssues(kind, dismissed);
  const items = useMemo(() => issues.data?.items ?? [], [issues.data]);
  const groups = useMemo(() => groupIssues(items), [items]);
  const sum = issues.data?.summary;
  const count = (k: "" | AutoIssueKind) => {
    if (!sum) return "";
    const n = k === "" ? sum.total : sum[k];
    return n ? ` (${n})` : "";
  };
  const allShut = groups.length > 0 && groups.every((g) => view.collapsed.includes(g.label));
  return (
    <section>
      <PageHeader
        title="Fix"
        subtitle={
          <>
            What{" "}
            <Link to="/auto" className="text-fg underline decoration-border underline-offset-2">
              automatic channels
            </Link>{" "}
            couldn&apos;t fix by itself. New problems send an alert (many at once are summarised in one). Your choices here are kept: they are never overwritten by the matcher.
          </>
        }
        actions={<BulkActions />}
      />
      <div className="mb-3 flex flex-wrap items-center gap-1.5">
        {tabs.map((t) => (
          <Button key={t.v} variant={kind === t.v ? "default" : "ghost"} onClick={() => setKind(t.v)}>
            {t.label}
            {count(t.v)}
          </Button>
        ))}
        <div className="ml-auto flex flex-wrap items-center gap-3">
          <label className="flex items-center gap-1.5 text-xs text-muted">
            <input type="checkbox" checked={dismissed} onChange={(e) => setDismissed(e.target.checked)} />
            Show dismissed{sum?.dismissed ? ` (${sum.dismissed})` : ""}
          </label>
          {view.byLeague && groups.length > 1 && (
            <Button variant="ghost" onClick={() => setView({ collapsed: allShut ? [] : groups.map((g) => g.label) })}>
              {allShut ? "Expand all" : "Collapse all"}
            </Button>
          )}
          <Toggle
            options={[
              { v: true, label: "By league" },
              { v: false, label: "One list" },
            ]}
            value={view.byLeague}
            onChange={(v) => setView({ byLeague: v })}
          />
        </div>
      </div>
      <WrongGames />
      <ErrorText error={issues.error} />
      {issues.data?.items.length === 0 && <Empty>Nothing to fix.</Empty>}
      {view.byLeague ? (
        <div className="flex flex-col gap-4">
          {groups.map((g) => (
            <LeagueGroup
              key={g.label}
              g={g}
              open={!view.collapsed.includes(g.label)}
              onToggle={() => setView({ collapsed: toggled(view.collapsed, g.label) })}
            />
          ))}
        </div>
      ) : (
        <IssueList issues={items} />
      )}
    </section>
  );
}

/** WrongGames lists event-channel streams whose captions name another game; nothing when there are none. */
function WrongGames() {
  const checks = useStreamChecks({ verdict: "wrong", current: true, limit: 50 });
  const items = checks.data?.items ?? [];
  if (items.length === 0) return <ErrorText error={checks.error} />;
  return (
    <div className="mb-5">
      <h2 className="mb-1 font-display text-sm font-semibold text-strong">Playing the wrong game ({items.length})</h2>
      <p className="mb-2 text-xs text-muted">
        These streams&apos; closed captions name another game than their label, so failover tries them last. Providers often move games between numbered
        slots during the day; a recheck clears it once the stream shows the right game again.
      </p>
      <div className="grid items-start gap-2 min-[1800px]:grid-cols-2">
        {items.map((c) => (
          <WrongGameRow key={c.stream_id} c={c} />
        ))}
      </div>
    </div>
  );
}

function WrongGameRow({ c }: { c: StreamCheck }) {
  const recheck = useRecheckStream();
  const ignore = useSetStreamCheckIgnored();
  const link = useSetEventLink();
  return (
    <div className="rounded-2xl border border-border bg-panel px-4 py-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone="bad">Wrong game</Badge>
        <span className="min-w-0 truncate font-mono text-xs" title={c.stream_name}>
          {c.stream_name}
        </span>
        <span className="text-xs text-muted">· {c.provider_name}</span>
        {c.channel_name && <span className="text-sm font-medium">{c.channel_name}</span>}
        <span className="ml-auto text-xs text-muted" title={formatDateTime(c.checked_at)}>
          checked {relativeTime(c.checked_at)}
        </span>
      </div>
      <p className="mt-1 text-sm">
        Labelled <span className="text-strong">{c.event_title}</span>, but seems to show <span className="text-strong">{c.detected_title || "another game"}</span>.
      </p>
      {c.heard.length > 0 && <p className="mt-0.5 text-xs text-muted">Heard in captions: {c.heard.slice(0, 6).join(", ")}</p>}
      <div className="mt-2 flex flex-wrap items-center gap-1.5">
        <Button variant="ghost" onClick={() => recheck.mutate(c.stream_id)} disabled={recheck.isPending || recheck.isSuccess}>
          {recheck.isSuccess ? "Checking…" : "Check again"}
        </Button>
        {c.detected_event_id != null && (
          <Button
            variant="ghost"
            onClick={() => link.mutate({ streamId: c.stream_id, mode: "manual", eventId: c.detected_event_id! })}
            disabled={link.isPending}
            title="Make this stream a feed of the game it shows (it may leave this channel)"
          >
            Link to {c.detected_title || "that game"}
          </Button>
        )}
        <Button
          variant="ghost"
          className="ml-auto"
          onClick={() => ignore.mutate({ id: c.stream_id, ignored: true })}
          disabled={ignore.isPending}
          title="Keep it in the normal failover order for this game"
        >
          It&apos;s the right game
        </Button>
      </div>
      <ErrorText error={recheck.error ?? ignore.error ?? link.error} />
    </div>
  );
}

/** IssueList lays issues out in one column, two on wide screens. */
function IssueList({ issues }: { issues: AutoIssue[] }) {
  return (
    <div className="grid items-start gap-2 min-[1800px]:grid-cols-2">
      {issues.map((is) => (
        <IssueRow key={is.id} is={is} />
      ))}
    </div>
  );
}

/** LeagueGroup is one league's collapsible section with its bulk actions. */
function LeagueGroup({ g, open, onToggle }: { g: IssueGroup; open: boolean; onToggle: () => void }) {
  const bulk = useBulkIssues();
  const [confirm, setConfirm] = useState(false);
  const open_ = g.issues.filter((is) => !is.dismissed);
  const hidden = g.issues.filter((is) => is.dismissed);
  // "Not an event" applies to stream issues only (no-guide issues are channels).
  const notEvent = g.issues.filter((is) => is.stream_id !== null && is.kind !== "no_guide");
  const run = (ids: number[], action: "dismiss" | "restore" | "not_event") =>
    bulk.mutate({ ids, action }, { onSuccess: () => setConfirm(false) });
  return (
    <div className="rounded-2xl border border-border bg-panel/40 p-2">
      <SectionToggle
        open={open}
        onToggle={onToggle}
        label={g.label}
        count={g.issues.length}
        actions={
          <>
            {notEvent.length > 0 &&
              (confirm ? (
                <>
                  <Button variant="danger" disabled={bulk.isPending} onClick={() => run(notEvent.map((is) => is.id), "not_event")}>
                    {bulk.isPending ? "Marking…" : `Mark ${notEvent.length} as not an event?`}
                  </Button>
                  <Button variant="ghost" onClick={() => setConfirm(false)}>
                    Cancel
                  </Button>
                </>
              ) : (
                <Button variant="ghost" onClick={() => setConfirm(true)} title={`None of these ${g.label} streams is a game: stop matching them`}>
                  Not an event ({notEvent.length})
                </Button>
              ))}
            {open_.length > 0 && (
              <Button variant="ghost" disabled={bulk.isPending} onClick={() => run(open_.map((is) => is.id), "dismiss")} title="Hide these until they go away">
                Dismiss {open_.length === g.issues.length ? "all" : open_.length}
              </Button>
            )}
            {hidden.length > 0 && (
              <Button variant="ghost" disabled={bulk.isPending} onClick={() => run(hidden.map((is) => is.id), "restore")}>
                Show {hidden.length} again
              </Button>
            )}
          </>
        }
      >
        {(Object.keys(g.kinds) as AutoIssueKind[]).map((k) => (
          <Badge key={k} tone={k === "unmatched_event" ? "bad" : "warn"}>
            {issueLabel[k]} {g.kinds[k]}
          </Badge>
        ))}
      </SectionToggle>
      {bulk.data && (
        <p className="px-2 text-xs text-muted">
          Done: {bulk.data.updated}
          {bulk.data.skipped > 0 ? `, ${bulk.data.skipped} skipped` : ""}.
        </p>
      )}
      <ErrorText error={bulk.error} />
      {open && (
        <div className="mt-2">
          <IssueList issues={g.issues} />
        </div>
      )}
    </div>
  );
}

function IssueRow({ is }: { is: AutoIssue }) {
  const link = useSetEventLink();
  const dismiss = useDismissIssue();
  const [searching, setSearching] = useState(false);
  const linkTo = (m: { event_id: number }) => is.stream_id && link.mutate({ streamId: is.stream_id, mode: "manual", eventId: m.event_id });
  return (
    <div className={`rounded-2xl border border-border bg-panel px-4 py-3 ${is.dismissed ? "opacity-60" : ""}`}>
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={is.kind === "unmatched_event" ? "bad" : "warn"}>{issueLabel[is.kind]}</Badge>
        {is.stream_name && (
          <span className="min-w-0 truncate font-mono text-xs" title={is.stream_name}>
            {is.stream_name}
          </span>
        )}
        {is.provider_name && <span className="text-xs text-muted">· {is.provider_name}</span>}
        {is.channel_name && <span className="text-sm font-medium">{is.channel_name}</span>}
        <span className="ml-auto text-xs text-muted" title={formatDateTime(is.first_seen_at)}>
          since {relativeTime(is.first_seen_at)}
          {is.alerted_at && " · alerted"}
        </span>
      </div>
      <p className="mt-1 text-sm text-muted">{is.message}</p>
      {is.candidates.length > 0 && (
        <div className="mt-2 flex flex-col gap-1">
          {is.candidates.map((c) => (
            <Candidate key={c.event_id} c={c} onPick={() => linkTo(c)} disabled={link.isPending} />
          ))}
        </div>
      )}
      {searching && is.stream_id && <EventSearch onPick={(id) => linkTo({ event_id: id })} />}
      <div className="mt-2 flex flex-wrap items-center gap-1.5">
        {is.stream_id && (
          <>
            <Button variant="ghost" onClick={() => setSearching(!searching)}>
              {searching ? "Close search" : "Find the event…"}
            </Button>
            <Button variant="ghost" onClick={() => link.mutate({ streamId: is.stream_id!, mode: "ignored" })} disabled={link.isPending}>
              Not an event
            </Button>
          </>
        )}
        {is.kind === "no_guide" && (
          <Link to="/guide/matching" className="px-2.5 text-sm text-muted hover:text-fg">
            Pick a guide…
          </Link>
        )}
        <Button variant="ghost" className="ml-auto" onClick={() => dismiss.mutate({ id: is.id, dismissed: !is.dismissed })}>
          {is.dismissed ? "Show again" : "Dismiss"}
        </Button>
      </div>
      <ErrorText error={link.error ?? dismiss.error} />
    </div>
  );
}

function Candidate({ c, onPick, disabled }: { c: AutoMatch; onPick: () => void; disabled: boolean }) {
  return (
    <div className="flex items-center gap-2 text-sm">
      <Badge tone={confidenceTone(c.confidence)}>{Math.round(c.confidence * 100)}%</Badge>
      <span className="font-medium">{c.event_name}</span>
      <span className="text-xs text-muted">
        {c.league_name} · {formatDateTime(c.start_at)} · {c.reason}
      </span>
      <Button className="ml-auto" onClick={onPick} disabled={disabled}>
        Link
      </Button>
    </div>
  );
}

function EventSearch({ onPick }: { onPick: (eventId: number) => void }) {
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim(), 250);
  const [{ from, to }] = useState(() => {
    const now = Date.now();
    return { from: new Date(now - 2 * 86_400_000).toISOString(), to: new Date(now + 14 * 86_400_000).toISOString() };
  });
  const events = useSportsEvents({ q: query, from, to, limit: 20 });
  return (
    <div className="mt-2 rounded-md border border-border p-2">
      <Input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder="Team, race weekend or league…" />
      {query && (
        <ul className="mt-2 flex flex-col divide-y divide-border">
          {events.data?.items.map((e) => (
            <li key={e.id} className="flex items-center gap-2 py-1 text-sm">
              <span className="min-w-0 flex-1 truncate">
                {e.name} <span className="text-xs text-muted">· {e.league_abbreviation || e.league_name} · {formatDateTime(e.start_at)}</span>
              </span>
              <Button onClick={() => onPick(e.id)}>Link</Button>
            </li>
          ))}
          {events.data?.items.length === 0 && <li className="py-1 text-sm text-muted">No events found.</li>}
        </ul>
      )}
    </div>
  );
}
