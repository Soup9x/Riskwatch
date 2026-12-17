import { GroupPicker } from "../components/GroupPicker";
import { useState, type FormEvent } from "react";
import { Link } from "react-router";
import {
  useLeagues,
  useAutoIgnored,
  useAutoDraftPreview,
  useAutoPreview,
  useAutoSettings,
  useAutoSources,
  useAutoStatus,
  useChannelGroups,
  useDeleteAutoSource,
  useProviders,
  useRestoreIgnored,
  useRunAuto,
  useSaveAutoSettings,
  useSaveAutoSource,
} from "../api/queries";
import type { AutoPreview, AutoSource, AutoSourceInput, AutoStreamKind } from "../api/types";
import { Badge, Button, Card, Checkbox, Modal, Empty, ErrorText, Field, Input, PageHeader, Select } from "../components/ui";
import { kindLabel } from "../lib/auto";
import { formatDateTime, relativeTime } from "../lib/time";

const groupModes = [
  { v: "league", label: "One group per series or league (F1, F1 events, ...)" },
  { v: "source", label: "Same as the provider's group" },
  { v: "fixed", label: "One group I pick" },
  { v: "none", label: "No group" },
] as const;

export default function AutoChannelsPage() {
  const sources = useAutoSources();
  const [editing, setEditing] = useState<AutoSource | "new" | null>(null);
  const [preview, setPreview] = useState<AutoSource | null>(null);
  return (
    <section>
      <PageHeader
        title="Automatic channels"
        subtitle={
          <>
            Hand provider groups to Riskwatch. Empty slots are skipped, event feeds become event channels named from the{" "}
            <Link to="/sports" className="text-fg underline decoration-border underline-offset-2">
              sports schedule
            </Link>{" "}
            that only exist around game time, and regular channels are merged across providers with their name, logo and guide. Your
            edits always win. Problems go to the{" "}
            <Link to="/fix" className="text-fg underline decoration-border underline-offset-2">
              Fix screen
            </Link>
            .
          </>
        }
        actions={
          <Button variant="primary" onClick={() => setEditing("new")}>
            + Add source
          </Button>
        }
      />
      <RunStatus />
      <ErrorText error={sources.error} />
      {sources.data?.length === 0 && <Empty>Nothing is managed yet. Add a source with the provider groups you want Riskwatch to look after.</Empty>}
      <div className="grid gap-3">
        {sources.data?.map((s) => (
          <SourceRow key={s.id} s={s} onEdit={() => setEditing(s)} onPreview={() => setPreview(s)} />
        ))}
      </div>
      <div className="mt-6 grid gap-4 lg:grid-cols-2">
        <SettingsCard />
        <IgnoredCard />
      </div>
      {editing && <SourceForm source={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      {preview && <PreviewDrawer source={preview} onClose={() => setPreview(null)} />}
    </section>
  );
}

function RunStatus() {
  const status = useAutoStatus();
  const run = useRunAuto();
  const last = run.data ?? status.data?.last;
  return (
    <div className="mb-4 flex flex-wrap items-center gap-3 rounded-2xl border border-border bg-panel px-4 py-2 text-sm">
      {last ? (
        <>
          <span className="text-muted" title={formatDateTime(last.ran_at)}>
            Last run {relativeTime(last.ran_at)}
          </span>
          <span>
            {last.event_channels} event channels · {last.regular_channels} regular
          </span>
          <span className="text-muted">
            {last.streams} streams: {last.event_feeds} event feeds, {last.alternate_feeds} alternate, {last.regular} regular,{" "}
            {last.placeholders} empty slots
          </span>
          {last.issues > 0 && (
            <Link to="/fix">
              <Badge tone="warn">{last.issues} to fix</Badge>
            </Link>
          )}
        </>
      ) : (
        <span className="text-muted">Runs every minute after changes, and every 5 minutes anyway.</span>
      )}
      <Button className="ml-auto" onClick={() => run.mutate()} disabled={run.isPending}>
        {run.isPending ? "Running…" : "Run now"}
      </Button>
      <ErrorText error={run.error} />
    </div>
  );
}

function SourceRow({ s, onEdit, onPreview }: { s: AutoSource; onEdit: () => void; onPreview: () => void }) {
  const what = [
    s.regular_channels && "regular channels",
    s.event_channels && "event channels",
    s.event_channels && s.alternate_feeds && "alternate feed channels",
  ]
    .filter(Boolean)
    .join(", ");
  const where = [s.provider_name || "all providers", s.group_include && `group ~ ${s.group_include}`, s.group_exclude && `not ${s.group_exclude}`]
    .filter(Boolean)
    .join(" · ");
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-2xl border border-border bg-panel px-4 py-3">
      <div className="min-w-48 flex-1">
        <div className="flex items-center gap-2">
          <span className="font-semibold">{s.name}</span>
          {s.enabled ? <Badge tone="ok">On</Badge> : <Badge>Off</Badge>}
        </div>
        <div className="mt-0.5 truncate text-xs text-muted">
          {where} · makes {what || "nothing"}
        </div>
      </div>
      <div className="text-sm tabular-nums">
        {s.channel_count} channel{s.channel_count === 1 ? "" : "s"}
      </div>
      <Button variant="ghost" onClick={onPreview}>
        Preview
      </Button>
      <Button variant="ghost" onClick={onEdit}>
        Edit
      </Button>
    </div>
  );
}

function SourceForm({ source, onClose }: { source: AutoSource | null; onClose: () => void }) {
  const save = useSaveAutoSource();
  const del = useDeleteAutoSource();
  const providers = useProviders();
  const groups = useChannelGroups();
  const [name, setName] = useState(source?.name ?? "");
  const [enabled, setEnabled] = useState(source?.enabled ?? true);
  const [providerId, setProviderId] = useState(source?.provider_id ?? 0);
  const [groupInclude, setGroupInclude] = useState(source?.group_include ?? "");
  const [groupExclude, setGroupExclude] = useState(source?.group_exclude ?? "");
  const [nameInclude, setNameInclude] = useState(source?.name_include ?? "");
  const [nameExclude, setNameExclude] = useState(source?.name_exclude ?? "");
  const [leagueIds, setLeagueIds] = useState<number[]>(source?.leagues ?? []);
  const [timeZone, setTimeZone] = useState(source?.time_zone ?? "America/New_York");
  const [regular, setRegular] = useState(source?.regular_channels ?? false);
  const [eventsOn, setEventsOn] = useState(source?.event_channels ?? true);
  const [alternates, setAlternates] = useState(source?.alternate_feeds ?? false);
  const [groupMode, setGroupMode] = useState<string>(source?.group_mode ?? "league");
  const [targetGroup, setTargetGroup] = useState(source?.target_group_id ?? 0);
  const [numberStart, setNumberStart] = useState(source?.number_start ? String(source.number_start) : "");
  const [sortOrder, setSortOrder] = useState(String(source?.sort_order ?? 0));
  const [confirmDelete, setConfirmDelete] = useState(false);

  const [previewing, setPreviewing] = useState<AutoSourceInput | null>(null);

  const buildInput = (): AutoSourceInput => ({
      name,
      enabled,
      provider_id: providerId,
      group_include: groupInclude,
      group_exclude: groupExclude,
      name_include: nameInclude,
      name_exclude: nameExclude,
      leagues: leagueIds,
      time_zone: timeZone,
      regular_channels: regular,
      event_channels: eventsOn,
      alternate_feeds: alternates,
      group_mode: groupMode as AutoSourceInput["group_mode"],
      target_group_id: groupMode === "fixed" ? targetGroup : 0,
      number_start: numberStart ? Number(numberStart) : 0,
      sort_order: Number(sortOrder) || 0,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ id: source?.id, input: buildInput() }, { onSuccess: onClose });
  };

  return (
    <Modal title={source ? `Edit ${source.name}` : "Add managed source"} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="F1" required />
        </Field>
        <Field label="Provider">
          <Select value={providerId} onChange={(e) => setProviderId(Number(e.target.value))}>
            <option value={0}>All providers</option>
            {providers.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </Select>
        </Field>
        <GroupPicker
          label="Provider groups"
          providerId={providerId}
          value={groupInclude}
          onChange={setGroupInclude}
          emptyMeans="every group"
          hint="Tick the groups to manage, or type a pattern (case-insensitive, e.g. ^F1|Formula) to also catch groups added later."
        />
        <GroupPicker label="Skip groups" providerId={providerId} value={groupExclude} onChange={setGroupExclude} emptyMeans="none skipped" />
        <Field label="Only stream names" hint="Optional pattern: keep only streams whose names match, e.g. UFC in a mixed PPV group. Empty keeps every name.">
          <Input value={nameInclude} onChange={(e) => setNameInclude(e.target.value)} placeholder="UFC" className="font-mono" />
        </Field>
        <Field label="Skip stream names" hint="Optional pattern, e.g. replay|radio.">
          <Input value={nameExclude} onChange={(e) => setNameExclude(e.target.value)} className="font-mono" />
        </Field>
        <LeaguePicker value={leagueIds} onChange={setLeagueIds} />
        <Field label="Time zone of times in stream names">
          <Input value={timeZone} onChange={(e) => setTimeZone(e.target.value)} />
        </Field>
        <div className="flex flex-col gap-2">
          <Checkbox label="Regular channels (merged across providers, named and guided from XMLTV)" checked={regular} onChange={setRegular} />
          <Checkbox label="Event channels (around game time, named from the schedule)" checked={eventsOn} onChange={setEventsOn} />
          <Checkbox
            label="Alternate feeds as their own event channels (driver cams, onboards, other broadcasters)"
            checked={alternates}
            onChange={setAlternates}
          />
          <p className="text-xs text-muted">
            Without that last option, alternate feeds are listed on the event in the sports schedule and can be watched in the browser.
          </p>
          <p className="text-xs text-muted">
            Regular channels are off for new sources: turn them on for groups of 24/7 channels (news, entertainment, sports networks).
            In a league's event group they mostly pick up local stations and unrelated channels. Team channels and local stations that
            carry a team's games are always used as backups for that team's next game instead.
          </p>
          <p className="text-xs text-muted">
            Regular channels also take backup streams from groups this source doesn't pick: streams with the same guide id, or the same
            name once country and quality tags are dropped ("UK: Sample TV HD" for "Sample TV"). If the source is limited to one provider,
            only that provider's. Each stream shows its provider and group in the channel editor.
          </p>
        </div>
        <Field label="Channel groups">
          <Select value={groupMode} onChange={(e) => setGroupMode(e.target.value)}>
            {groupModes.map((g) => (
              <option key={g.v} value={g.v}>
                {g.label}
              </option>
            ))}
          </Select>
        </Field>
        {groupMode === "fixed" && (
          <Field label="Group">
            <Select value={targetGroup} onChange={(e) => setTargetGroup(Number(e.target.value))}>
              <option value={0}>Pick a group…</option>
              {groups.data?.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <div className="grid grid-cols-2 gap-3">
          <Field label="First regular channel number" hint="Empty: the first free number.">
            <Input type="number" min={1} max={99999} value={numberStart} onChange={(e) => setNumberStart(e.target.value)} />
          </Field>
          <Field label="Order" hint="Lower claims streams first.">
            <Input type="number" value={sortOrder} onChange={(e) => setSortOrder(e.target.value)} />
          </Field>
        </div>
        <Checkbox label="Enabled" checked={enabled} onChange={setEnabled} />
        <ErrorText error={save.error ?? del.error} />
        <div className="flex items-center gap-2">
          <Button type="submit" variant="primary" disabled={save.isPending}>
            Save
          </Button>
          <Button onClick={() => setPreviewing(buildInput())} title="See what these settings would do, before saving">
            Preview
          </Button>
          <Button onClick={onClose}>Cancel</Button>
          {source &&
            (confirmDelete ? (
              <Button variant="danger" className="ml-auto" onClick={() => del.mutate(source.id, { onSuccess: onClose })}>
                Stop managing (channels stay)
              </Button>
            ) : (
              <Button variant="ghost" className="ml-auto" onClick={() => setConfirmDelete(true)}>
                Delete
              </Button>
            ))}
        </div>
      </form>
      {previewing && (
        <DraftPreview
          sourceId={source?.id}
          input={previewing}
          title={`Preview: ${name.trim() || source?.name || "new source"} (not saved yet)`}
          onClose={() => setPreviewing(null)}
        />
      )}
    </Modal>
  );
}

const kinds: AutoStreamKind[] = ["event", "alternate", "camera", "team", "regular", "placeholder", "ignored"];

function PreviewDrawer({ source, onClose }: { source: AutoSource; onClose: () => void }) {
  const [kind, setKind] = useState<string>("");
  const preview = useAutoPreview(source.id, kind || undefined);
  return (
    <Modal title={`What happens to ${source.name}`} onClose={onClose} wide>
      <PreviewResults p={preview.data} error={preview.error} kind={kind} setKind={setKind} />
    </Modal>
  );
}

/** DraftPreview dry-runs the Add/Edit form's settings, as if saved and enabled. */
function DraftPreview({ sourceId, input, title, onClose }: { sourceId?: number; input: AutoSourceInput; title: string; onClose: () => void }) {
  const [kind, setKind] = useState<string>("");
  const preview = useAutoDraftPreview(sourceId, input, kind || undefined);
  return (
    <Modal title={title} onClose={onClose} wide>
      <p className="mb-3 rounded-xl border border-border bg-field px-3 py-2 text-xs text-muted">
        Nothing is saved or created yet. Streams that sources earlier in the order already claim stay theirs. Close this to keep
        editing.
      </p>
      {preview.isFetching && !preview.data && <p className="text-sm text-muted">Working it out…</p>}
      <PreviewResults p={preview.data} error={preview.error} kind={kind} setKind={setKind} />
    </Modal>
  );
}

function PreviewResults({ p, error, kind, setKind }: { p: AutoPreview | undefined; error: unknown; kind: string; setKind: (k: string) => void }) {
  return (
    <>
      <ErrorText error={error} />
      {p && (
        <p className="mb-3 text-sm text-muted">
          {Object.values(p.counts).reduce((a, b) => a + b, 0)} streams make {p.channels} channel{p.channels === 1 ? "" : "s"}.
        </p>
      )}
      <div className="mb-3 flex flex-wrap gap-1.5">
        <Button variant={kind === "" ? "default" : "ghost"} onClick={() => setKind("")}>
          All
        </Button>
        {kinds.map((k) => (
          <Button key={k} variant={kind === k ? "default" : "ghost"} onClick={() => setKind(k)}>
            {kindLabel[k]} {p?.counts[k] ? `(${p.counts[k]})` : ""}
          </Button>
        ))}
      </div>
      <div className="flex flex-col divide-y divide-border rounded-lg border border-border">
        {p?.items.map((it) => (
          <div key={it.stream_id} className="px-3 py-2 text-sm">
            <div className="flex items-center gap-2">
              <Badge tone={it.kind === "placeholder" || it.kind === "ignored" ? "muted" : "ok"}>{kindLabel[it.kind]}</Badge>
              <span className="truncate font-mono text-xs" title={it.name}>
                {it.name}
              </span>
            </div>
            <div className="mt-0.5 text-xs text-muted">
              {it.channel ? (
                <>
                  → <span className="text-fg">{it.channel}</span>
                  {it.active_from && it.active_until && ` · listed ${formatDateTime(it.active_from)} – ${formatDateTime(it.active_until)}`}
                </>
              ) : (
                it.note
              )}
              {it.match && ` · ${Math.round(it.match.confidence * 100)}% ${it.match.reason}`}
            </div>
          </div>
        ))}
        {p && p.items.length === 0 && <div className="px-3 py-4 text-sm text-muted">Nothing here.</div>}
      </div>
      {p && p.total > p.items.length && <p className="mt-2 text-xs text-muted">Showing {p.items.length} of {p.total}.</p>}
    </>
  );
}

function SettingsCard() {
  const settings = useAutoSettings();
  const save = useSaveAutoSettings();
  const s = settings.data;
  const [draft, setDraft] = useState<Record<string, string>>({});
  if (!s) return <Card title="Event channels">{settings.isPending ? "Loading…" : <ErrorText error={settings.error} />}</Card>;
  const val = (k: keyof typeof s) => draft[k] ?? String(s[k]);
  const set = (k: string) => (e: { target: { value: string } }) => setDraft({ ...draft, [k]: e.target.value });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(
      {
        event_lead_minutes: Number(val("event_lead_minutes")),
        event_lag_minutes: Number(val("event_lag_minutes")),
        event_number_start: Number(val("event_number_start")),
        match_threshold: Number(val("match_threshold")),
        keep_ended_hours: Number(val("keep_ended_hours")),
      },
      { onSuccess: () => setDraft({}) },
    );
  };
  return (
    <Card title="Event channels">
      <form onSubmit={submit} className="grid grid-cols-2 gap-3">
        <Field label="Appear before the start (minutes)">
          <Input type="number" min={0} max={1440} value={val("event_lead_minutes")} onChange={set("event_lead_minutes")} />
        </Field>
        <Field label="Stay after the end (minutes)">
          <Input type="number" min={0} max={720} value={val("event_lag_minutes")} onChange={set("event_lag_minutes")} />
        </Field>
        <Field label="First event channel number">
          <Input type="number" min={1} max={99000} value={val("event_number_start")} onChange={set("event_number_start")} />
        </Field>
        <Field label="Match threshold" hint="0.5–1. Weaker matches stay unlinked and show on the Fix screen.">
          <Input type="number" step={0.05} min={0.5} max={1} value={val("match_threshold")} onChange={set("match_threshold")} />
        </Field>
        <Field label="Delete ended channels after (hours)">
          <Input type="number" min={0} max={168} value={val("keep_ended_hours")} onChange={set("keep_ended_hours")} />
        </Field>
        <div className="col-span-2 flex items-center gap-2">
          <Button type="submit" variant="primary" disabled={save.isPending || Object.keys(draft).length === 0}>
            Save
          </Button>
          <ErrorText error={save.error} />
        </div>
      </form>
    </Card>
  );
}

const IGNORED_SHOWN = 10;

/**
 * IgnoredCard lists deleted automatic channels: a "don't create again"
 * list. Removing an entry (Restore) brings the channel back, so the only
 * other action is clearing entries that nothing lists any more (they would
 * leave by themselves an hour after deletion).
 */
function IgnoredCard() {
  const ignored = useAutoIgnored();
  const restore = useRestoreIgnored();
  const [q, setQ] = useState("");
  const [all, setAll] = useState(false);
  const list = ignored.data ?? [];
  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const matching = words.length
    ? list.filter((i) => words.every((w) => `${i.name} ${i.key}`.toLowerCase().includes(w)))
    : list;
  const shown = all || words.length ? matching : matching.slice(0, IGNORED_SHOWN);
  const finished = list.filter((i) => !i.listed).length;
  return (
    <Card
      title={
        <span>
          Blocked automatic channels
          {list.length > 0 && <span className="ml-2 text-xs font-normal tabular-nums text-muted">{list.length}</span>}
        </span>
      }
    >
      <p className="mb-3 text-xs text-muted">
        Automatic channels you deleted. Riskwatch won't create them again while a source still lists them. Restore one to bring
        it back. Ones nothing lists any more clear themselves an hour after you deleted them, or right away with{" "}
        <em>Clear finished</em>.
      </p>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        {list.length > IGNORED_SHOWN && (
          <Input
            type="search"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Find a blocked channel…"
            className="min-w-0 flex-1"
          />
        )}
        <span className="ml-auto flex gap-1.5">
          {finished > 0 && (
            <Button
              variant="ghost"
              onClick={() => restore.mutate("finished")}
              disabled={restore.isPending}
              title="Remove the entries no source lists any more. Nothing comes back."
            >
              Clear finished ({finished})
            </Button>
          )}
          {list.length > 1 && (
            <Button variant="ghost" onClick={() => restore.mutate("all")} disabled={restore.isPending} title="Every blocked channel comes back on the next run">
              Restore all
            </Button>
          )}
        </span>
      </div>
      <ErrorText error={ignored.error ?? restore.error} />
      {list.length === 0 && <p className="text-sm text-muted">None.</p>}
      {list.length > 0 && matching.length === 0 && <p className="text-sm text-muted">No blocked channel matches.</p>}
      <ul className="flex flex-col divide-y divide-border">
        {shown.map((i) => (
          <li key={i.key} className="flex items-center gap-2 py-1.5 text-sm">
            <span className="min-w-0 flex-1 truncate" title={i.key}>
              {i.name || i.key}
            </span>
            {i.listed ? (
              <Badge title="A source still produces this channel; it stays blocked">still listed</Badge>
            ) : (
              <Badge tone="ok" title="Nothing lists it any more; it clears itself an hour after deletion">
                finished
              </Badge>
            )}
            <span className="w-20 text-right text-xs text-muted">{relativeTime(i.created_at)}</span>
            <Button variant="ghost" onClick={() => restore.mutate(i.key)} disabled={restore.isPending}>
              Restore
            </Button>
          </li>
        ))}
      </ul>
      {!words.length && matching.length > IGNORED_SHOWN && (
        <button type="button" onClick={() => setAll(!all)} className="mt-2 text-xs text-muted hover:text-fg">
          {all ? "Show fewer" : `Show all ${matching.length}`}
        </button>
      )}
    </Card>
  );
}

/**
 * LeaguePicker limits a source to games of some leagues. Leagues with the
 * same name from two data sources show as one chip (the server counts both).
 */
function LeaguePicker({ value, onChange }: { value: number[]; onChange: (ids: number[]) => void }) {
  const leagues = useLeagues();
  const byName = new Map<string, number[]>();
  for (const l of leagues.data ?? []) {
    const ids = byName.get(l.name) ?? [];
    ids.push(l.id);
    byName.set(l.name, ids);
  }
  const names = [...byName.keys()].sort((a, b) => a.localeCompare(b));
  const toggle = (ids: number[]) => {
    const on = ids.some((id) => value.includes(id));
    onChange(on ? value.filter((id) => !ids.includes(id)) : [...value, ids[0]!]);
  };
  return (
    <Field
      label="Only games of these leagues"
      hint="Optional. Pick leagues to keep only their games, e.g. AHL in a streaming service's hockey group that also carries junior games. Other event listings get no channel and no Fix issue. None picked keeps every game."
    >
      <div className="flex flex-wrap gap-1.5">
        {names.length === 0 && <span className="text-xs text-muted">No leagues added yet (Sports leagues page).</span>}
        {names.map((n) => {
          const ids = byName.get(n)!;
          const on = ids.some((id) => value.includes(id));
          return (
            <button
              key={n}
              type="button"
              aria-pressed={on}
              onClick={() => toggle(ids)}
              className={`rounded-full border px-2.5 py-1 text-xs ${on ? "border-accent bg-accent-soft text-strong" : "border-border text-muted hover:text-strong"}`}
            >
              {n}
            </button>
          );
        })}
      </div>
    </Field>
  );
}
