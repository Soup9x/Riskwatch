import { useState, type FormEvent } from "react";
import { Link } from "react-router";
import {
  useDeleteLeague,
  useLeagueRefreshes,
  useLeagues,
  useParseNames,
  useProviders,
  useRefreshLeague,
  useSaveLeague,
  useSearchTSDBLeagues,
  useSportsCatalog,
} from "../api/queries";
import { useDebounced } from "../lib/useDebounced";
import type { League, LeagueInput, NamePreview, SportsKind, SportsSource } from "../api/types";
import { Badge, Button, Checkbox, Modal, Empty, ErrorText, Field, Input, Logo, PageHeader, Select } from "../components/ui";
import { formatDateTime, relativeTime } from "../lib/time";

const sourceLabel: Record<SportsSource, string> = {
  espn: "ESPN",
  thesportsdb: "TheSportsDB",
  provider: "Provider streams",
};

export default function LeaguesPage() {
  const leagues = useLeagues();
  const [editing, setEditing] = useState<League | "new" | null>(null);
  const [history, setHistory] = useState<League | null>(null);
  return (
    <section>
      <PageHeader
        title="Sports leagues"
        subtitle={
          <>
            Schedules Riskwatch keeps for event matching and the{" "}
            <Link to="/sports" className="text-fg underline decoration-border underline-offset-2">
              sports schedule
            </Link>
            : from ESPN, TheSportsDB, or the event names in your own provider&apos;s streams. An empty response never wipes a known schedule.
          </>
        }
        actions={
          <Button variant="primary" onClick={() => setEditing("new")}>
            + Add league
          </Button>
        }
      />
      <ErrorText error={leagues.error} />
      {leagues.data?.length === 0 && <Empty>No leagues yet. Add one from the catalog, or read events from your provider&apos;s stream names.</Empty>}
      <div className="grid gap-3">
        {leagues.data?.map((l) => (
          <LeagueRow key={l.id} l={l} onEdit={() => setEditing(l)} onHistory={() => setHistory(l)} />
        ))}
      </div>
      {editing && <LeagueForm league={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      {history && <HistoryDrawer league={history} onClose={() => setHistory(null)} />}
    </section>
  );
}

function statusBadge(l: League) {
  if (l.refreshing) return <Badge tone="warn">Refreshing…</Badge>;
  if (!l.enabled) return <Badge>Disabled</Badge>;
  if (l.last_error) return <Badge tone="bad">Problem</Badge>;
  if (!l.last_success_at) return <Badge>Not loaded</Badge>;
  return <Badge tone="ok">OK</Badge>;
}

function Stat({ label, value, title }: { label: string; value: string; title?: string }) {
  return (
    <div className="min-w-20" title={title}>
      <div className="text-[11px] uppercase tracking-wide text-muted">{label}</div>
      <div className="text-sm tabular-nums">{value}</div>
    </div>
  );
}

function LeagueRow({ l, onEdit, onHistory }: { l: League; onEdit: () => void; onHistory: () => void }) {
  const refresh = useRefreshLeague();
  const [notice, setNotice] = useState("");
  const where =
    l.source === "provider"
      ? [l.provider_name || "all providers", l.group_filter && `group ~ ${l.group_filter}`, l.name_filter && `name ~ ${l.name_filter}`]
          .filter(Boolean)
          .join(" · ")
      : `${sourceLabel[l.source]} ${l.source_key}`;
  return (
    <div className="rounded-2xl border border-border bg-panel px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Logo src={l.logo_url} name={l.abbreviation || l.name} />
        <div className="min-w-48 flex-1">
          <div className="flex items-center gap-2">
            <span className="font-semibold">{l.name}</span>
            {statusBadge(l)}
            <Badge>{sourceLabel[l.source]}</Badge>
            {l.kind === "motorsport" && <Badge>Motorsport</Badge>}
          </div>
          <div className="mt-0.5 truncate text-xs text-muted">{where}</div>
        </div>
        <Stat label="Events" value={l.event_count.toLocaleString()} />
        <Stat label="Teams" value={l.team_count.toLocaleString()} />
        <Stat label="Window" value={`-${l.days_back}d / +${l.days_ahead}d`} />
        <Stat label="Last refresh" value={relativeTime(l.last_refresh_at)} title={formatDateTime(l.last_refresh_at)} />
        <div className="flex items-center gap-1.5">
          <Button onClick={() => refresh.mutate({ id: l.id }, { onError: (err) => setNotice(err.message) })} disabled={l.refreshing || refresh.isPending}>
            Refresh
          </Button>
          <Button variant="ghost" onClick={onHistory}>
            History
          </Button>
          <Button variant="ghost" onClick={onEdit}>
            Edit
          </Button>
        </div>
      </div>
      {l.last_error && !l.refreshing && (
        <p className="mt-2 text-xs text-warn">
          {l.last_error}
          {l.last_error.includes("force") && (
            <Button variant="ghost" className="ml-2 !py-0 text-xs" onClick={() => refresh.mutate({ id: l.id, force: true })}>
              Accept anyway
            </Button>
          )}
        </p>
      )}
      {notice && <p className="mt-2 text-xs text-muted">{notice}</p>}
    </div>
  );
}

const intervals = [
  { v: 0, label: "Manual only" },
  { v: 15, label: "Every 15 minutes" },
  { v: 30, label: "Every 30 minutes" },
  { v: 60, label: "Every hour" },
  { v: 180, label: "Every 3 hours" },
  { v: 720, label: "Every 12 hours" },
  { v: 1440, label: "Daily" },
];

function LeagueForm({ league, onClose }: { league: League | null; onClose: () => void }) {
  const save = useSaveLeague();
  const del = useDeleteLeague();
  const providers = useProviders();
  const catalog = useSportsCatalog(league === null);
  const isNew = league === null;
  const [source, setSource] = useState<SportsSource>(league?.source ?? "espn");
  const [sourceKey, setSourceKey] = useState(league?.source_key ?? "");
  const [name, setName] = useState(league?.name ?? "");
  const [kind, setKind] = useState<SportsKind>(league?.kind ?? "team");
  const [providerId, setProviderId] = useState<number>(league?.provider_id ?? 0);
  const [groupFilter, setGroupFilter] = useState(league?.group_filter ?? "");
  const [nameFilter, setNameFilter] = useState(league?.name_filter ?? "");
  const [timeZone, setTimeZone] = useState(league?.time_zone || "America/New_York");
  const [daysBack, setDaysBack] = useState(String(league?.days_back ?? 1));
  const [daysAhead, setDaysAhead] = useState(String(league?.days_ahead ?? 7));
  const [interval, setRefreshEvery] = useState(league?.refresh_interval_minutes ?? 60);
  const [enabled, setEnabled] = useState(league?.enabled ?? true);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [picked, setPicked] = useState(false);
  const [leagueQ, setLeagueQ] = useState("");
  const leagueQuery = useDebounced(leagueQ.trim());
  const tsdb = useSearchTSDBLeagues(leagueQuery, isNew && source === "thesportsdb");
  const known = catalog.data?.filter((c) => c.source === source) ?? [];

  const pick = (key: string) => {
    setSourceKey(key);
    const c = catalog.data?.find((x) => x.source === source && x.source_key === key);
    if (c) {
      setName(c.name);
      setKind(c.kind);
    }
    setPicked(!!c);
  };
  const pickFound = (c: { source_key: string; name: string; kind: SportsKind }) => {
    setSourceKey(c.source_key);
    setName(c.name);
    setKind(c.kind);
    setPicked(true);
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const input: LeagueInput = {
      name: name || undefined,
      enabled,
      days_back: Number(daysBack),
      days_ahead: Number(daysAhead),
      refresh_interval_minutes: interval,
    };
    if (isNew) {
      input.source = source;
      if (source !== "provider") input.source_key = sourceKey;
    }
    // New ESPN/TheSportsDB leagues take their kind from the catalog or slug.
    // A league picked from TheSportsDB search has a kind guessed from its sport.
    if (!isNew || source === "provider" || (source === "thesportsdb" && picked)) input.kind = kind;
    if (source === "provider") {
      input.provider_id = providerId;
      input.group_filter = groupFilter;
      input.name_filter = nameFilter;
      input.time_zone = timeZone;
    }
    save.mutate({ id: league?.id, input }, { onSuccess: onClose });
  };

  return (
    <Modal title={isNew ? "Add league" : `Edit ${league.name}`} onClose={onClose} wide={source === "provider"}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        {isNew ? (
          <Field label="Source">
            <Select value={source} onChange={(e) => setSource(e.target.value as SportsSource)}>
              <option value="espn">ESPN (major US leagues, soccer, F1, IndyCar)</option>
              <option value="thesportsdb">TheSportsDB (F2, MotoGP and many more)</option>
              <option value="provider">My provider&apos;s event streams (read times from stream names)</option>
            </Select>
          </Field>
        ) : (
          <p className="text-sm text-muted">
            {sourceLabel[league.source]} {league.source_key}
          </p>
        )}
        {isNew && source !== "provider" && (
          <>
            {source === "thesportsdb" && (
              <Field
                label="Find a league"
                hint={
                  tsdb.data?.limited
                    ? "TheSportsDB's free key lists only a few leagues beyond these. Set RISKWATCH_THESPORTSDB_API_KEY to a personal key to search them all."
                    : undefined
                }
              >
                <Input value={leagueQ} onChange={(e) => setLeagueQ(e.target.value)} type="search" placeholder="AHL, Liga MX, darts, KHL…" />
                <ul className="mt-2 max-h-56 overflow-y-auto rounded-xl border border-border bg-field">
                  {tsdb.data?.items.map((c) => (
                    <li key={c.source_key}>
                      <button
                        type="button"
                        onClick={() => pickFound(c)}
                        className={`flex w-full items-center justify-between gap-3 px-3 py-1.5 text-left text-sm hover:bg-panel ${
                          c.source_key === sourceKey ? "bg-accent-soft text-accent-fg" : "text-strong"
                        }`}
                      >
                        <span className="truncate">{c.name}</span>
                        <span className="shrink-0 text-xs text-muted">
                          {c.sport} · {c.source_key}
                        </span>
                      </button>
                    </li>
                  ))}
                  {tsdb.data?.items.length === 0 && <li className="px-3 py-2 text-sm text-muted">No leagues match.</li>}
                </ul>
              </Field>
            )}
            {source === "espn" && known.length > 0 && (
              <Field label="Popular">
                <Select value={known.some((c) => c.source_key === sourceKey) ? sourceKey : ""} onChange={(e) => pick(e.target.value)}>
                  <option value="">Choose, or type below…</option>
                  {known.map((c) => (
                    <option key={c.source_key} value={c.source_key}>
                      {c.name}
                    </option>
                  ))}
                </Select>
              </Field>
            )}
            <Field
              label={source === "espn" ? "ESPN league slug" : "TheSportsDB league id"}
              hint={source === "espn" ? "<sport>/<league>, e.g. basketball/nba, soccer/eng.league_cup, racing/f1" : "The number in the league's thesportsdb.com address, e.g. 4486 for Formula 2"}
            >
              <Input
                value={sourceKey}
                onChange={(e) => {
                  setSourceKey(e.target.value);
                  setPicked(false);
                }}
                required placeholder={source === "espn" ? "basketball/nba" : "4486"} />
            </Field>
          </>
        )}
        <Field label="Name" hint={isNew && source !== "provider" ? "Leave blank to use the catalog or source name." : undefined}>
          <Input value={name} onChange={(e) => setName(e.target.value)} required={source === "provider" || !isNew} maxLength={100} />
        </Field>
        {source === "provider" && (
          <ProviderFields
            providers={providers.data?.map((p) => ({ id: p.id, name: p.name })) ?? []}
            providerId={providerId}
            setProviderId={setProviderId}
            groupFilter={groupFilter}
            setGroupFilter={setGroupFilter}
            nameFilter={nameFilter}
            setNameFilter={setNameFilter}
            timeZone={timeZone}
            setTimeZone={setTimeZone}
            leagueId={league?.id}
          />
        )}
        {(source === "provider" || !isNew) && (
          <Field label="Kind">
            <Select value={kind} onChange={(e) => setKind(e.target.value as SportsKind)}>
              <option value="team">Team games</option>
              <option value="motorsport">Motorsport (sessions per race weekend)</option>
              <option value="other">Other (one named event)</option>
            </Select>
          </Field>
        )}
        <div className="grid grid-cols-3 gap-3">
          <Field label="Days back">
            <Input value={daysBack} onChange={(e) => setDaysBack(e.target.value)} type="number" min={0} max={14} />
          </Field>
          <Field label="Days ahead">
            <Input value={daysAhead} onChange={(e) => setDaysAhead(e.target.value)} type="number" min={1} max={30} />
          </Field>
          <Field label="Refresh">
            <Select value={interval} onChange={(e) => setRefreshEvery(Number(e.target.value))}>
              {intervals.map((i) => (
                <option key={i.v} value={i.v}>
                  {i.label}
                </option>
              ))}
              {!intervals.some((i) => i.v === interval) && <option value={interval}>Every {interval} min</option>}
            </Select>
          </Field>
        </div>
        {source === "provider" && <p className="text-xs text-muted">Provider leagues also refresh after every provider refresh.</p>}
        <Checkbox label="Enabled" checked={enabled} onChange={setEnabled} />
        <ErrorText error={save.error ?? del.error} />
        <div className="flex items-center justify-between gap-2 pt-2">
          <div>
            {!isNew &&
              (confirmDelete ? (
                <Button variant="danger" onClick={() => del.mutate(league.id, { onSuccess: onClose })}>
                  Delete league, teams and events?
                </Button>
              ) : (
                <Button variant="ghost" onClick={() => setConfirmDelete(true)}>
                  Delete…
                </Button>
              ))}
          </div>
          <div className="flex gap-2">
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="primary" type="submit" disabled={save.isPending}>
              {save.isPending ? "Saving…" : isNew ? "Add league" : "Save"}
            </Button>
          </div>
        </div>
      </form>
    </Modal>
  );
}

function ProviderFields(props: {
  providers: { id: number; name: string }[];
  providerId: number;
  setProviderId: (v: number) => void;
  groupFilter: string;
  setGroupFilter: (v: string) => void;
  nameFilter: string;
  setNameFilter: (v: string) => void;
  timeZone: string;
  setTimeZone: (v: string) => void;
  leagueId?: number;
}) {
  const parse = useParseNames();
  const [sample, setSample] = useState("");
  const runSample = () => {
    const names = sample.split("\n").map((s) => s.trim()).filter(Boolean);
    if (names.length) parse.mutate({ names, time_zone: props.timeZone });
  };
  return (
    <>
      <Field label="Provider">
        <Select value={props.providerId} onChange={(e) => props.setProviderId(Number(e.target.value))}>
          <option value={0}>All providers</option>
          {props.providers.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </Select>
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Group filter" hint="Regex on the stream group, e.g. ^F1">
          <Input value={props.groupFilter} onChange={(e) => props.setGroupFilter(e.target.value)} className="font-mono" />
        </Field>
        <Field label="Name filter" hint="Regex on the stream name, e.g. F1TV|\(F1\)">
          <Input value={props.nameFilter} onChange={(e) => props.setNameFilter(e.target.value)} className="font-mono" />
        </Field>
      </div>
      <Field label="Time zone of times in names" hint="IANA zone, e.g. America/New_York, Europe/London, UTC">
        <Input value={props.timeZone} onChange={(e) => props.setTimeZone(e.target.value)} required />
      </Field>
      <div className="rounded-md border border-border p-3">
        <div className="mb-2 text-xs font-medium uppercase tracking-wide text-muted">Check what Riskwatch reads</div>
        <textarea
          value={sample}
          onChange={(e) => setSample(e.target.value)}
          rows={3}
          placeholder="Paste stream names, one per line"
          className="w-full rounded-md border border-border bg-surface px-2.5 py-1 font-mono text-xs text-fg focus:border-muted focus:outline-none"
        />
        <div className="mt-2 flex gap-2">
          <Button onClick={runSample} disabled={parse.isPending || !sample.trim()}>
            Parse names
          </Button>
          {props.leagueId && (
            <Button onClick={() => parse.mutate({ league_id: props.leagueId })} disabled={parse.isPending}>
              Parse this league&apos;s saved streams
            </Button>
          )}
        </div>
        <ErrorText error={parse.error} />
        {parse.data && <PreviewTable rows={parse.data} />}
      </div>
    </>
  );
}

function PreviewTable({ rows }: { rows: NamePreview[] }) {
  if (rows.length === 0) return <Empty>No streams match the filters.</Empty>;
  return (
    <table className="mt-3 w-full table-fixed text-xs">
      <thead className="text-left text-muted">
        <tr>
          <th className="w-1/2 pb-1 font-medium">Stream name</th>
          <th className="pb-1 font-medium">Read as</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-border">
        {rows.map((r, i) => (
          <tr key={r.stream_id ?? i}>
            <td className="truncate py-1 pr-2 font-mono" title={r.name}>
              {r.name}
            </td>
            <td className="py-1">
              {r.event ? (
                <>
                  <span className="text-fg">{r.event}</span>
                  {r.parsed.feed && <Badge>{r.parsed.feed}</Badge>}
                  <span className="ml-1 text-muted">{r.parsed.date_only ? `${formatDateTime(r.parsed.start)} (day only)` : formatDateTime(r.parsed.start)}</span>
                </>
              ) : (
                <span className="text-muted">{r.parsed.placeholder ? "Empty slot, skipped" : "No start time, skipped"}</span>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function HistoryDrawer({ league, onClose }: { league: League; onClose: () => void }) {
  const refreshes = useLeagueRefreshes(league.id);
  return (
    <Modal title={`${league.name}: refresh history`} onClose={onClose}>
      <ErrorText error={refreshes.error} />
      {refreshes.data?.length === 0 && <Empty>No refreshes yet.</Empty>}
      <ol className="flex flex-col gap-2">
        {refreshes.data?.map((r) => (
          <li key={r.id} className="rounded-md border border-border px-3 py-2">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <Badge tone={r.status === "ok" ? "ok" : r.status === "kept" ? "warn" : "bad"}>{r.status === "kept" ? "kept last good" : r.status}</Badge>
              <span title={formatDateTime(r.started_at)}>{relativeTime(r.started_at)}</span>
              {r.status === "ok" && (
                <span className="text-muted">
                  {r.events.toLocaleString()} events · +{r.added} ~{r.changed} −{r.removed}
                </span>
              )}
            </div>
            {r.message && <p className={`mt-1 text-xs ${r.status === "ok" ? "text-muted" : "text-warn"}`}>{r.message}</p>}
          </li>
        ))}
      </ol>
    </Modal>
  );
}
