import { useState } from "react";
import { Link } from "react-router";
import { useAutoIssues, useDismissIssue, useLinkSuggested, useRunAuto, useSetEventLink, useSportsEvents } from "../api/queries";
import type { AutoIssue, AutoIssueKind, AutoMatch } from "../api/types";
import { Badge, Button, Empty, ErrorText, Input, PageHeader } from "../components/ui";
import { confidenceTone, issueLabel } from "../lib/auto";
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

/** FixPage lists what automatic channels could not sort out on their own. */
export default function FixPage() {
  const [kind, setKind] = useState<"" | AutoIssueKind>("");
  const [dismissed, setDismissed] = useState(false);
  const issues = useAutoIssues(kind, dismissed);
  const sum = issues.data?.summary;
  const count = (k: "" | AutoIssueKind) => {
    if (!sum) return "";
    const n = k === "" ? sum.total : sum[k];
    return n ? ` (${n})` : "";
  };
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
        <label className="ml-auto flex items-center gap-1.5 text-xs text-muted">
          <input type="checkbox" checked={dismissed} onChange={(e) => setDismissed(e.target.checked)} />
          Show dismissed{sum?.dismissed ? ` (${sum.dismissed})` : ""}
        </label>
      </div>
      <ErrorText error={issues.error} />
      {issues.data?.items.length === 0 && <Empty>Nothing to fix.</Empty>}
      <div className="flex flex-col gap-2">
        {issues.data?.items.map((is) => (
          <IssueRow key={is.id} is={is} />
        ))}
      </div>
    </section>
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
