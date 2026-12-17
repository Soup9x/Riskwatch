import { useMemo, useState, type FormEvent, type MouseEvent } from "react";
import { useSearchParams } from "react-router";
import {
  useBulkChannels,
  useChannel,
  useChannelGroups,
  useChannels,
  useDeleteChannel,
  useDeleteGroup,
  useRecheckStream,
  useSaveChannel,
  useSaveGroup,
  useSetChannelStreams,
  useStreams,
  type ChannelState,
} from "../api/queries";
import type { Channel, ChannelGroup, ChannelInput, ChannelStream, Stream } from "../api/types";
import { autoState, channelState, groupChannels, lockedLabel, type ChannelSection } from "../lib/auto";
import { Badge, Button, Checkbox, Chip, Modal, Empty, ErrorText, Field, Highlight, Input, Logo, PageHeader, SectionToggle, Select, Toggle } from "../components/ui";
import { GameLayout } from "../components/sports";
import { WatchButton } from "../components/WatchButton";
import { CheckBadge, HealthBadge, QualityBadge } from "../components/HealthBadge";
import { checkApplies, checkDetail } from "../lib/checks";
import { healthDetail } from "../lib/health";
import { qualityDetail } from "../lib/quality";
import { useOpenGame } from "../lib/sportsHooks";
import { toggled, useStoredView } from "../lib/useStored";
import { useMinute } from "../lib/useMinute";
import { move, toggle } from "../lib/order";
import { useDebounced } from "../lib/useDebounced";

const PAGE = 200;
/** In the league view a page holds more, so a league isn't split across pages. */
const LEAGUE_PAGE = 600;

const ALL_STATES: ChannelState[] = ["live", "upcoming", "ended", "regular"];
const stateLabel: Record<ChannelState, string> = { live: "Live", upcoming: "Upcoming", ended: "Ended", regular: "Regular" };
const stateHint: Record<ChannelState, string> = {
  live: "Event channels on air now (in apps)",
  upcoming: "Event channels whose window hasn't opened yet",
  ended: "Event channels whose game is over (deleted after a day)",
  regular: "Every channel that isn't an automatic event channel",
};

/** The page's filters and layout, remembered between visits. Ended channels are hidden by default. */
type ChannelsView = { states: ChannelState[]; byLeague: boolean; collapsed: string[] };

export default function ChannelsPage() {
  const [params, setParams] = useSearchParams();
  const groupParam = params.get("group") ?? "all";
  const [q, setQ] = useState(params.get("q") ?? "");
  const query = useDebounced(q);
  const [offset, setOffset] = useState(0);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [open, setOpen] = useState<number | "new" | null>(params.get("channel") ? Number(params.get("channel")) : null);
  const [view, setView] = useStoredView<ChannelsView>("riskwatch.channels.view", { states: ["live", "upcoming", "regular"], byLeague: true, collapsed: [] });
  const states = ALL_STATES.filter((st) => view.states.includes(st));
  const page = view.byLeague ? LEAGUE_PAGE : PAGE;
  const now = useMinute();

  const filter = {
    q: query || undefined,
    group_id: groupParam !== "all" && groupParam !== "none" ? Number(groupParam) : undefined,
    ungrouped: groupParam === "none" || undefined,
    state: states.length === ALL_STATES.length || states.length === 0 ? undefined : states,
    counts: true,
    limit: page,
    offset,
  };
  const channels = useChannels(filter);
  const groups = useChannelGroups();
  const items = useMemo(() => channels.data?.items ?? [], [channels.data]);
  const total = channels.data?.total ?? 0;
  const counts = channels.data?.states;
  const sections = useMemo(() => groupChannels(items, now), [items, now]);
  const toggleState = (st: ChannelState) => {
    const next = toggled(states, st);
    setOffset(0);
    // Nothing picked shows everything rather than an empty page.
    setView({ states: next.length === 0 ? ALL_STATES : next });
  };
  const hiddenEnded = !states.includes("ended") && (counts?.ended ?? 0) > 0;

  const selectGroup = (g: string) => {
    setOffset(0);
    setSelected(new Set());
    const next = new URLSearchParams(params);
    if (g === "all") next.delete("group");
    else next.set("group", g);
    setParams(next, { replace: true });
  };

  const allOnPage = items.length > 0 && items.every((c) => selected.has(c.id));

  return (
    <GameLayout>
      <section className="flex gap-5">
        <GroupSidebar groups={groups.data ?? []} current={groupParam} onSelect={selectGroup} />
        <div className="@container min-w-0 flex-1">
          <PageHeader
            title="Channels"
            subtitle={`${total.toLocaleString()} channel${total === 1 ? "" : "s"}. Search matches channel names and the raw provider names of their streams.`}
            actions={
              <Button variant="primary" onClick={() => setOpen("new")}>
                + New channel
              </Button>
            }
          />
          <Input
            value={q}
            onChange={(e) => {
              setQ(e.target.value);
              setOffset(0);
            }}
            placeholder="Search channels, e.g. raptors hornets or espn"
            className="mb-3 w-full"
            type="search"
          />
          <div className="mb-3 flex flex-wrap items-center gap-1.5">
            {ALL_STATES.map((st) => (
              <Chip key={st} on={states.includes(st)} onClick={() => toggleState(st)} title={stateHint[st]}>
                {st === "live" && (counts?.live ?? 0) > 0 && <span className="h-1.5 w-1.5 rounded-full bg-live" />}
                {stateLabel[st]} <span className="text-muted">{counts ? counts[st] : ""}</span>
              </Chip>
            ))}
            {hiddenEnded && <span className="text-xs text-muted">{counts?.ended} ended hidden</span>}
            <span className="ml-auto">
              <Toggle
                options={[
                  { v: true, label: "By league" },
                  { v: false, label: "By number" },
                ]}
                value={view.byLeague}
                onChange={(v) => {
                  setOffset(0);
                  setView({ byLeague: v });
                }}
              />
            </span>
          </div>
          {selected.size > 0 && <BulkBar ids={[...selected]} groups={groups.data ?? []} onDone={() => setSelected(new Set())} />}
          <ErrorText error={channels.error} />
          {items.length === 0 && !channels.isPending ? (
            <Empty>
              {query || filter.state ? "No channels match these filters." : "No channels here yet. Create one, or add a sync rule to build them from a provider."}
            </Empty>
          ) : view.byLeague ? (
            <div className="grid items-start gap-3 @[80rem]:grid-cols-2 @[130rem]:grid-cols-3">
              {sections.map((sec) => (
                <Section
                  key={sec.key}
                  sec={sec}
                  now={now}
                  query={query}
                  open={!view.collapsed.includes(sec.key)}
                  onToggle={() => setView({ collapsed: toggled(view.collapsed, sec.key) })}
                  selected={selected}
                  onSelect={setSelected}
                  onOpen={setOpen}
                />
              ))}
            </div>
          ) : (
            <div className="overflow-hidden rounded-lg border border-border">
              <table className="w-full text-sm">
                <thead className="bg-panel text-left text-[11px] uppercase tracking-wide text-muted">
                  <tr>
                    <th className="w-8 px-3 py-2">
                      <input
                        type="checkbox"
                        className="accent-accent"
                        checked={allOnPage}
                        onChange={() =>
                          setSelected(allOnPage ? new Set() : new Set([...selected, ...items.map((c) => c.id)]))
                        }
                        aria-label="Select all on page"
                      />
                    </th>
                    <th className="w-16 px-2 py-2">#</th>
                    <th className="px-2 py-2">Channel</th>
                    <th className="px-2 py-2">Group</th>
                    <th className="px-2 py-2">Streams</th>
                    <th className="px-2 py-2" />
                  </tr>
                </thead>
                <tbody>
                  {items.map((c) => (
                    <ChannelRow
                      key={c.id}
                      c={c}
                      query={query}
                      checked={selected.has(c.id)}
                      onCheck={() => setSelected(toggle(selected, c.id))}
                      onOpen={() => setOpen(c.id)}
                    />
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {total > page && (
            <div className="mt-3 flex items-center gap-2 text-sm text-muted">
              <Button disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - page))}>
                ← Prev
              </Button>
              {offset + 1}–{Math.min(offset + page, total)} of {total.toLocaleString()}
              <Button disabled={offset + page >= total} onClick={() => setOffset(offset + page)}>
                Next →
              </Button>
            </div>
          )}
        </div>
        {open !== null && (
          <ChannelDrawer id={open === "new" ? null : open} groups={groups.data ?? []} onClose={() => setOpen(null)} onCreated={(id) => setOpen(id)} />
        )}
      </section>
    </GameLayout>
  );
}

/** stateText says when an event channel is on, for its badge. */
function stateText(c: Channel, now: Date): { label: string; tone: "ok" | "muted" | "warn"; title?: string } | null {
  if (c.auto?.kind !== "event") return null;
  const st = channelState(c, now);
  const fmt = (at: string | null | undefined) =>
    at
      ? new Date(at).toLocaleString(undefined, {
          ...(new Date(at).toDateString() === now.toDateString() ? {} : { weekday: "short" }),
          hour: "numeric",
          minute: "2-digit",
        })
      : "";
  if (st === "live") {
    // Name-only channels have no schedule behind them: their times are the
    // provider's listing plus a typical game length.
    const parts = [c.auto.starts_at && `Started ${fmt(c.auto.starts_at)}`, c.auto.active_until && `listed until ${fmt(c.auto.active_until)}`];
    let title = parts.filter(Boolean).join(", ");
    if (c.auto.event_id == null) title += `${title ? ". " : ""}Times come from the provider's stream name; no league schedule confirms the game is on.`;
    return { label: "On air", tone: "ok", title };
  }
  const when = fmt(st === "upcoming" ? (c.auto.starts_at ?? c.auto.active_from) : c.auto.active_until);
  return st === "upcoming" ? { label: when ? `Starts ${when}` : "Upcoming", tone: "muted" } : { label: "Ended", tone: "warn" };
}

/** GameButton opens an event channel's game: beside the list on wide screens, else in a window. */
function GameButton({ eventId }: { eventId: number }) {
  const open = useOpenGame();
  return (
    <button
      type="button"
      onClick={(e: MouseEvent) => {
        e.stopPropagation();
        open(eventId);
      }}
      title="Game details and where else to watch"
      className="shrink-0 rounded-full border border-border px-2.5 py-0.5 text-xs font-medium text-muted transition-colors hover:border-accent-line hover:text-fg"
    >
      Game
    </button>
  );
}

/** Section is one league (event channels) or channel group (everything else) in the league view. */
function Section({
  sec,
  now,
  query,
  open,
  onToggle,
  selected,
  onSelect,
  onOpen,
}: {
  sec: ChannelSection;
  now: Date;
  query: string;
  open: boolean;
  onToggle: () => void;
  selected: Set<number>;
  onSelect: (s: Set<number>) => void;
  onOpen: (id: number) => void;
}) {
  const ids = sec.channels.map((c) => c.id);
  const all = ids.every((id) => selected.has(id));
  return (
    <div className="min-w-0 rounded-2xl border border-border bg-panel/40 p-2">
      <SectionToggle
        open={open}
        onToggle={onToggle}
        label={sec.label}
        count={sec.channels.length}
        actions={
          <label className="flex items-center gap-1.5 px-1 text-xs text-muted" title="Select every channel in this section">
            <input
              type="checkbox"
              className="accent-accent"
              checked={all}
              onChange={() => {
                const next = new Set(selected);
                for (const id of ids) {
                  if (all) next.delete(id);
                  else next.add(id);
                }
                onSelect(next);
              }}
            />
            All
          </label>
        }
      >
        {sec.kind === "group" && <span className="text-xs font-normal text-muted">group</span>}
        {sec.live > 0 && (
          <span className="flex items-center gap-1 text-xs font-normal text-live">
            <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-live" />
            {sec.live} live
          </span>
        )}
      </SectionToggle>
      {open && (
        <ul className="mt-1 divide-y divide-border overflow-hidden rounded-xl border border-border bg-panel">
          {sec.channels.map((c) => (
            <ChannelLine
              key={c.id}
              c={c}
              now={now}
              query={query}
              checked={selected.has(c.id)}
              onCheck={() => onSelect(toggle(selected, c.id))}
              onOpen={() => onOpen(c.id)}
            />
          ))}
        </ul>
      )}
    </div>
  );
}

/** ChannelLine is a compact channel row for the league view. */
function ChannelLine({ c, now, query, checked, onCheck, onOpen }: { c: Channel; now: Date; query: string; checked: boolean; onCheck: () => void; onOpen: () => void }) {
  const st = stateText(c, now);
  const dead = c.stream_count > 0 && c.active_stream_count === 0;
  return (
    <li
      role="button"
      tabIndex={0}
      onClick={onOpen}
      onKeyDown={(e) => e.key === "Enter" && e.target === e.currentTarget && onOpen()}
      className={`flex cursor-pointer items-center gap-2 px-2.5 py-1.5 text-sm hover:bg-panel-hover ${c.enabled ? "" : "opacity-50"}`}
    >
      <input
        type="checkbox"
        className="accent-accent"
        checked={checked}
        onClick={(e) => e.stopPropagation()}
        onChange={onCheck}
        aria-label={`Select ${c.name}`}
      />
      <span className="w-11 shrink-0 text-right text-xs tabular-nums text-muted">{c.number ?? "—"}</span>
      <Logo src={c.logo_url} name={c.name} />
      <span className="min-w-0 flex-1 truncate font-medium" title={c.name}>
        <Highlight text={c.name} query={query} />
      </span>
      {st && (
        <Badge tone={st.tone} title={st.title}>
          {st.label}
        </Badge>
      )}
      {c.auto && c.auto.locked.length > 0 && (
        <span className="text-xs text-muted" title={lockedLabel(c.auto.locked)}>
          ✎
        </span>
      )}
      {!c.enabled && <Badge>disabled</Badge>}
      <span className="w-10 shrink-0 text-right text-xs tabular-nums text-muted" title="Streams (live / linked)">
        {c.stream_count === 0 ? <Badge tone="warn">none</Badge> : dead ? <Badge tone="bad">0/{c.stream_count}</Badge> : c.stream_count}
      </span>
      {c.auto?.event_id != null && <GameButton eventId={c.auto.event_id} />}
      {c.enabled && c.active_stream_count > 0 && <WatchButton channelId={c.id} compact />}
    </li>
  );
}

/** autoBadge marks channels that automatic channel management owns. */
function autoBadge(c: Channel) {
  const state = autoState(c.auto);
  if (!state || !c.auto) return null;
  const locked = lockedLabel(c.auto.locked);
  return (
    <span title={locked || "Managed by automatic channels"}>
      <Badge tone={state.tone}>{state.label}</Badge>
    </span>
  );
}

/** AutoNote explains an automatic channel and lets the user hand edited fields back. */
function AutoNote({ channel }: { channel: Channel }) {
  const save = useSaveChannel();
  const auto = channel.auto;
  if (!auto) return null;
  const locked = auto.locked;
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-2xl border border-border bg-panel px-3 py-2 text-xs text-muted">
      <span>
        {auto.kind === "event" ? "Event channel" : "Automatic channel"}: Riskwatch keeps its name, logo, guide and backup streams up to date
        {auto.kind === "regular" ? " (backups: the same channel from any of the provider's groups; see each stream's group below)." : "."}
        {locked.length > 0 ? ` ${lockedLabel(locked)} (kept as you set them).` : " Edits you make here are kept."}
      </span>
      {locked.length > 0 && (
        <Button
          className="ml-auto"
          disabled={save.isPending}
          onClick={() =>
            save.mutate({
              id: channel.id,
              input: { name: channel.name, group_id: channel.group_id ?? 0, logo_url: channel.logo_url, tvg_id: channel.tvg_id, enabled: channel.enabled, unlock: locked },
            })
          }
        >
          Let Riskwatch manage again
        </Button>
      )}
      <ErrorText error={save.error} />
    </div>
  );
}

function ChannelRow({ c, query, checked, onCheck, onOpen }: { c: Channel; query: string; checked: boolean; onCheck: () => void; onOpen: () => void }) {
  const dead = c.stream_count > 0 && c.active_stream_count === 0;
  return (
    <tr className={`cursor-pointer border-t border-border hover:bg-panel-hover ${c.enabled ? "" : "opacity-50"}`} onClick={onOpen}>
      <td className="px-3 py-1.5" onClick={(e) => e.stopPropagation()}>
        <input type="checkbox" className="accent-accent" checked={checked} onChange={onCheck} aria-label={`Select ${c.name}`} />
      </td>
      <td className="px-2 py-1.5 tabular-nums text-muted">{c.number ?? "—"}</td>
      <td className="px-2 py-1.5">
        <div className="flex items-center gap-2">
          <Logo src={c.logo_url} name={c.name} />
          <span className="font-medium">
            <Highlight text={c.name} query={query} />
          </span>
          {c.rule_id !== null && (
            <span title="Created by a sync rule">
              <Badge>auto</Badge>
            </span>
          )}
          {autoBadge(c)}
          {!c.enabled && <Badge>disabled</Badge>}
          {(c.auto?.event_id != null || (c.enabled && c.active_stream_count > 0)) && (
            <span className="ml-auto flex items-center gap-1.5">
              {c.auto?.event_id != null && <GameButton eventId={c.auto.event_id} />}
              {c.enabled && c.active_stream_count > 0 && <WatchButton channelId={c.id} compact />}
            </span>
          )}
        </div>
      </td>
      <td className="px-2 py-1.5 text-muted">{c.group_name || "—"}</td>
      <td className="px-2 py-1.5">
        {c.stream_count === 0 ? (
          <Badge tone="warn">none</Badge>
        ) : dead ? (
          <Badge tone="bad" title="The provider no longer lists any of this channel's streams">
            0 / {c.stream_count} live
          </Badge>
        ) : (
          <span className="tabular-nums text-muted">
            {c.active_stream_count === c.stream_count ? c.stream_count : `${c.active_stream_count} / ${c.stream_count}`}
          </span>
        )}
      </td>
      <td className="px-2 py-1.5 text-right text-muted">›</td>
    </tr>
  );
}

function GroupSidebar({ groups, current, onSelect }: { groups: ChannelGroup[]; current: string; onSelect: (g: string) => void }) {
  const save = useSaveGroup();
  const del = useDeleteGroup();
  const [name, setName] = useState("");
  const [renaming, setRenaming] = useState<ChannelGroup | null>(null);

  const item = (key: string, label: string, count?: number, g?: ChannelGroup) => (
    <li key={key} className="group flex items-center">
      <button
        type="button"
        onClick={() => onSelect(key)}
        className={`flex flex-1 items-center justify-between rounded-md px-2 py-1 text-left text-sm ${
          current === key ? "bg-panel-hover text-fg" : "text-muted hover:bg-panel-hover hover:text-fg"
        }`}
      >
        <span className="truncate">{label}</span>
        {count !== undefined && <span className="ml-2 text-xs tabular-nums">{count}</span>}
      </button>
      {g && (
        <button type="button" className="ml-1 hidden px-1 text-xs text-muted hover:text-fg group-hover:block" onClick={() => setRenaming(g)} title="Rename or delete">
          ⋯
        </button>
      )}
    </li>
  );

  const create = (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    save.mutate({ name }, { onSuccess: () => setName("") });
  };

  return (
    <aside className="hidden w-52 shrink-0 md:block">
      <h2 className="mb-2 px-2 text-[11px] font-medium uppercase tracking-wide text-muted">Groups</h2>
      <ul className="flex flex-col gap-0.5">
        {item("all", "All channels")}
        {item("none", "Ungrouped")}
        {groups.map((g) => item(String(g.id), g.name, g.channel_count, g))}
      </ul>
      <form onSubmit={create} className="mt-3 flex gap-1 px-1">
        <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="New group" className="min-w-0 flex-1 !py-0.5" maxLength={100} />
        <Button type="submit" disabled={!name.trim()}>
          +
        </Button>
      </form>
      <div className="px-1 pt-2">
        <ErrorText error={save.error ?? del.error} />
      </div>
      {renaming && (
        <Modal title={`Group: ${renaming.name}`} onClose={() => setRenaming(null)}>
          <RenameGroup
            group={renaming}
            onSave={(n) => save.mutate({ id: renaming.id, name: n }, { onSuccess: () => setRenaming(null) })}
            onDelete={() =>
              del.mutate(renaming.id, {
                onSuccess: () => {
                  setRenaming(null);
                  onSelect("all");
                },
              })
            }
          />
        </Modal>
      )}
    </aside>
  );
}

function RenameGroup({ group, onSave, onDelete }: { group: ChannelGroup; onSave: (name: string) => void; onDelete: () => void }) {
  const [name, setName] = useState(group.name);
  return (
    <div className="flex flex-col gap-4">
      <Field label="Name">
        <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />
      </Field>
      <div className="flex justify-between">
        <Button variant="danger" onClick={onDelete}>
          Delete group ({group.channel_count} channels become ungrouped)
        </Button>
        <Button variant="primary" onClick={() => onSave(name)} disabled={!name.trim()}>
          Save
        </Button>
      </div>
    </div>
  );
}

function BulkBar({ ids, groups, onDone }: { ids: number[]; groups: ChannelGroup[]; onDone: () => void }) {
  const bulk = useBulkChannels();
  const [start, setStart] = useState("");
  const [confirm, setConfirm] = useState(false);
  const run = (body: Parameters<typeof bulk.mutate>[0], clear = false) => bulk.mutate(body, { onSuccess: () => clear && onDone() });

  return (
    <div className="mb-3 flex flex-wrap items-center gap-2 rounded-lg border border-accent/40 bg-accent/5 px-3 py-2 text-sm">
      <span className="font-medium">{ids.length} selected</span>
      <Select
        value=""
        onChange={(e) => e.target.value !== "" && run({ ids, action: "update", set: { group_id: Number(e.target.value) } })}
      >
        <option value="">Move to group…</option>
        <option value="0">(no group)</option>
        {groups.map((g) => (
          <option key={g.id} value={g.id}>
            {g.name}
          </option>
        ))}
      </Select>
      <Button onClick={() => run({ ids, action: "update", set: { enabled: true } })}>Enable</Button>
      <Button onClick={() => run({ ids, action: "update", set: { enabled: false } })}>Disable</Button>
      <span className="flex items-center gap-1">
        <Input value={start} onChange={(e) => setStart(e.target.value)} type="number" min={1} placeholder="from #" className="w-24" />
        <Button disabled={!start} onClick={() => run({ ids, action: "renumber", start: Number(start) })} title="Numbers in the order shown, skipping numbers already used">
          Renumber
        </Button>
      </span>
      {confirm ? (
        <Button variant="danger" onClick={() => run({ ids, action: "delete" }, true)}>
          Really delete {ids.length}?
        </Button>
      ) : (
        <Button variant="danger" onClick={() => setConfirm(true)}>
          Delete
        </Button>
      )}
      <Button variant="ghost" onClick={onDone}>
        Clear
      </Button>
      {bulk.error && <span className="text-live">{bulk.error.message}</span>}
    </div>
  );
}

function ChannelDrawer({ id, groups, onClose, onCreated }: { id: number | null; groups: ChannelGroup[]; onClose: () => void; onCreated: (id: number) => void }) {
  const channel = useChannel(id);
  if (id !== null && !channel.data) {
    return (
      <Modal title="Channel" onClose={onClose}>
        {channel.error ? <ErrorText error={channel.error} /> : <p className="text-muted">Loading…</p>}
      </Modal>
    );
  }
  return (
    <Modal title={channel.data?.name ?? "New channel"} onClose={onClose} wide>
      <ChannelEditor key={channel.data?.id ?? "new"} channel={channel.data ?? null} groups={groups} onClose={onClose} onCreated={onCreated} />
    </Modal>
  );
}

function ChannelEditor({ channel, groups, onClose, onCreated }: { channel: Channel | null; groups: ChannelGroup[]; onClose: () => void; onCreated: (id: number) => void }) {
  const save = useSaveChannel();
  const del = useDeleteChannel();
  const setStreams = useSetChannelStreams();
  const [name, setName] = useState(channel?.name ?? "");
  const [number, setNumber] = useState(channel?.number != null ? String(channel.number) : "");
  const [groupId, setGroupId] = useState(channel?.group_id ?? 0);
  const [logo, setLogo] = useState(channel?.logo_url ?? "");
  const [tvgId, setTvgId] = useState(channel?.tvg_id ?? "");
  const [enabled, setEnabled] = useState(channel?.enabled ?? true);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const streams: ChannelStream[] = channel?.streams ?? [];

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const input: ChannelInput = { name, group_id: groupId, logo_url: logo, tvg_id: tvgId, enabled };
    if (number !== "" || channel) input.number = number === "" ? 0 : Number(number);
    save.mutate({ id: channel?.id, input }, { onSuccess: (c) => (channel ? onClose() : onCreated(c.id)) });
  };

  const reorder = (ids: number[]) => channel && setStreams.mutate({ id: channel.id, streamIds: ids });
  const ids = streams.map((s) => s.id);
  const order = channel?.stream_order ?? "health";
  const pinned = streams.filter((s) => s.pinned).map((s) => s.id);
  const setOrder = (input: ChannelInput) => channel && save.mutate({ id: channel.id, input });
  const togglePin = (id: number) => setOrder({ pinned_stream_ids: pinned.includes(id) ? pinned.filter((x) => x !== id) : [...pinned, id] });

  return (
    <div className="flex flex-col gap-6">
      {channel?.auto && <AutoNote channel={channel} />}
      <form onSubmit={submit} className="grid grid-cols-6 gap-3">
        <div className="col-span-4">
          <Field label="Name">
            <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={200} />
          </Field>
        </div>
        <div className="col-span-2">
          <Field label="Number">
            <Input value={number} onChange={(e) => setNumber(e.target.value)} type="number" min={1} max={99999} placeholder="auto" />
          </Field>
        </div>
        <div className="col-span-3">
          <Field label="Group">
            <Select value={groupId} onChange={(e) => setGroupId(Number(e.target.value))} className="w-full">
              <option value={0}>(no group)</option>
              {groups.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <div className="col-span-3">
          <Field label="EPG id (tvg-id)">
            <Input value={tvgId} onChange={(e) => setTvgId(e.target.value)} />
          </Field>
        </div>
        <div className="col-span-6">
          <Field label="Logo URL">
            <div className="flex items-center gap-2">
              <Logo src={logo} name={name || "?"} />
              <Input value={logo} onChange={(e) => setLogo(e.target.value)} className="flex-1" placeholder="https://…" />
            </div>
          </Field>
        </div>
        <div className="col-span-6 flex items-center justify-between">
          <Checkbox label="Enabled" checked={enabled} onChange={setEnabled} />
          <div className="flex gap-2">
            {channel &&
              (confirmDelete ? (
                <Button variant="danger" onClick={() => del.mutate(channel.id, { onSuccess: onClose })}>
                  Delete channel?
                </Button>
              ) : (
                <Button variant="ghost" onClick={() => setConfirmDelete(true)}>
                  Delete…
                </Button>
              ))}
            <Button variant="primary" type="submit" disabled={save.isPending}>
              {channel ? "Save" : "Create channel"}
            </Button>
          </div>
        </div>
        <div className="col-span-6">
          <ErrorText error={save.error ?? del.error} />
          {channel?.rule_id != null && (
            <p className="text-xs text-muted">
              Created by a sync rule. Your edits here are kept when the rule runs again; removed streams stay removed; deleting stops the rule recreating it.
            </p>
          )}
        </div>
      </form>

      {channel && (
        <div>
          <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-xs font-medium uppercase tracking-wide text-muted">Streams ({streams.length})</h3>
            <label className="flex items-center gap-2 text-xs text-muted">
              Failover order
              <Select value={order} onChange={(e) => setOrder({ stream_order: e.target.value as "health" | "manual" })} aria-label="Failover order">
                <option value="health">Most reliable first</option>
                <option value="manual">As listed</option>
              </Select>
            </label>
          </div>
          <p className="mb-2 text-xs text-muted">
            {order === "health"
              ? "Pinned streams are tried first, then the most reliable. Among streams within 10 points the better picture goes first (1080p60 before 720p30), else the listed order stands."
              : "Pinned streams are tried first, then the rest as listed."}{" "}
            “Tried” shows the order a new viewer gets.
          </p>
          <ErrorText error={setStreams.error} />
          {streams.length === 0 && <p className="text-sm text-muted">No streams yet. Add some below.</p>}
          <ol className="flex flex-col gap-1">
            {streams.map((s, i) => (
              <li key={s.id} className="flex items-center gap-2 rounded-md border border-border px-2 py-1.5 text-sm">
                <span className="w-5 text-center text-xs tabular-nums text-muted">{i + 1}</span>
                <HealthBadge score={s.health} />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate" title="Provider's name for this stream">
                      {s.name}
                    </span>
                    <QualityBadge quality={s.quality} />
                    <CheckBadge check={s.check} />
                    {s.waiting && (
                      <Badge
                        tone="warn"
                        title="It shows the provider's “waiting for the live signal” screen right now. New viewers try it after streams that show a picture."
                      >
                        waiting screen
                      </Badge>
                    )}
                  </div>
                  <div className="truncate text-xs text-muted">
                    {s.provider_name} · {s.group_title || "no group"}
                    {s.tvg_id && ` · ${s.tvg_id}`} · {healthDetail(s.health)}
                    {s.quality && ` · ${qualityDetail(s.quality)}`}
                  </div>
                  {s.check && checkApplies(s.check) && s.check.verdict === "wrong" && (
                    <div className="truncate text-xs text-accent-fg" title={checkDetail(s.check)}>
                      {checkDetail(s.check)}. Tried last until a recheck passes.
                    </div>
                  )}
                </div>
                {channel.auto?.event_id != null && <RecheckButton streamId={s.id} />}
                {s.failover_rank > 0 && (
                  <span className="whitespace-nowrap text-xs tabular-nums text-muted" title="Position a new viewer's connection tries this stream in">
                    Tried #{s.failover_rank}
                  </span>
                )}
                {s.removed_at && (
                  <Badge tone="bad" title="The provider no longer lists this stream">
                    gone
                  </Badge>
                )}
                <Button
                  variant={s.pinned ? "primary" : "ghost"}
                  onClick={() => togglePin(s.id)}
                  disabled={save.isPending}
                  aria-pressed={s.pinned}
                  title={s.pinned ? "Unpin" : "Pin: always try this stream before unpinned ones"}
                >
                  {s.pinned ? "Pinned" : "Pin"}
                </Button>
                <Button variant="ghost" disabled={i === 0} onClick={() => reorder(move(ids, i, i - 1))} aria-label="Move up">
                  ↑
                </Button>
                <Button variant="ghost" disabled={i === streams.length - 1} onClick={() => reorder(move(ids, i, i + 1))} aria-label="Move down">
                  ↓
                </Button>
                <Button variant="ghost" onClick={() => reorder(ids.filter((x) => x !== s.id))} aria-label="Remove">
                  ✕
                </Button>
              </li>
            ))}
          </ol>
          <AddStreams exclude={new Set(ids)} onAdd={(sid) => reorder([...ids, sid])} />
        </div>
      )}
    </div>
  );
}

/** RecheckButton reads a stream's captions again now (in the background) to see which game it plays. */
function RecheckButton({ streamId }: { streamId: number }) {
  const recheck = useRecheckStream();
  const label = recheck.isPending ? "…" : recheck.isSuccess ? "Checking" : recheck.isError ? "Can't check" : "Check";
  return (
    <Button
      variant="ghost"
      onClick={() => recheck.mutate(streamId)}
      disabled={recheck.isPending || recheck.isSuccess}
      title={
        recheck.error instanceof Error
          ? recheck.error.message
          : "Read this stream's captions for a minute to see which game it plays (uses a free provider connection, or the stream someone is watching)"
      }
    >
      {label}
    </Button>
  );
}

/** AddStreams searches provider streams to link to a channel. */
export function AddStreams({ exclude, onAdd }: { exclude: Set<number>; onAdd: (id: number) => void }) {
  const [q, setQ] = useState("");
  const query = useDebounced(q);
  const streams = useStreams({ q: query, limit: 30 }, query.trim() !== "");
  return (
    <div className="mt-4">
      <h3 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted">Add streams</h3>
      <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search provider streams by name, group or provider" className="w-full" type="search" />
      <ul className="mt-2 flex flex-col">
        {streams.data?.items.map((s: Stream) => (
          <li key={s.id} className="flex items-center gap-2 border-b border-border/60 py-1.5 text-sm">
            <div className="min-w-0 flex-1">
              <div className="truncate">
                <Highlight text={s.name} query={query} />
              </div>
              <div className="truncate text-xs text-muted">
                {s.provider_name} · <Highlight text={s.group_title || "no group"} query={query} />
                {s.channel_count > 0 && ` · in ${s.channel_count} channel${s.channel_count > 1 ? "s" : ""}`}
              </div>
            </div>
            <Button disabled={exclude.has(s.id)} onClick={() => onAdd(s.id)}>
              {exclude.has(s.id) ? "Added" : "Add"}
            </Button>
          </li>
        ))}
      </ul>
      {query && streams.data?.total === 0 && <p className="py-2 text-sm text-muted">No streams match.</p>}
    </div>
  );
}
