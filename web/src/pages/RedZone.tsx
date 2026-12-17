import { useState, type FormEvent } from "react";
import { useAutoSources, useDeleteRedZone, useLeagues, useLockRedZone, useRedZone, useSaveRedZone } from "../api/queries";
import type { RedZoneGame, RedZoneInput, RedZoneStatus } from "../api/types";
import { Badge, Button, Card, Checkbox, Empty, ErrorText, Field, Input, LiveBadge, Modal, PageHeader, Select } from "../components/ui";
import { WatchButton } from "../components/WatchButton";
import { DWELL_OPTIONS, excitement, leaguesLabel, onAir, reasonsFor } from "../lib/redzone";
import { useSpoilerFree } from "../lib/sportsHooks";
import { relativeTime } from "../lib/time";
import { useUser } from "../lib/user";

export default function RedZonePage() {
  const user = useUser();
  const admin = user.role === "admin";
  const list = useRedZone();
  const leagues = useLeagues();
  const [editing, setEditing] = useState<RedZoneStatus | "new" | null>(null);
  const items = list.data?.items ?? [];
  return (
    <section>
      <PageHeader
        title="RedZone"
        subtitle="Channels that cut to whichever game is most exciting right now: close scores late in the game, the red zone, power plays, runners in scoring position. They are ordinary channels, so Plex, Jellyfin (HDHomeRun), your playlists and the TV apps show them too."
        actions={
          admin && (
            <Button variant="primary" onClick={() => setEditing("new")}>
              New RedZone channel
            </Button>
          )
        }
      />
      <ErrorText error={list.error} />
      {items.length === 0 && !list.isPending ? (
        <Empty>
          {admin
            ? "No RedZone channels yet. Make one for a league (NFL only, NHL only) or for every league you follow."
            : "No RedZone channels yet. An admin can make one."}
        </Empty>
      ) : (
        <div className="grid gap-4 @container">
          {items.map((s) => (
            <ChannelCard key={s.channel_id} s={s} admin={admin} leagues={leagues.data} onEdit={() => setEditing(s)} />
          ))}
        </div>
      )}
      {editing && <Editor s={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
    </section>
  );
}

type LeagueList = ReturnType<typeof useLeagues>["data"];

function ChannelCard({ s, admin, leagues, onEdit }: { s: RedZoneStatus; admin: boolean; leagues: LeagueList; onEdit: () => void }) {
  const spoilerFree = useSpoilerFree();
  const remove = useDeleteRedZone();
  const lock = useLockRedZone();
  const now = onAir(s);
  const filters = [leaguesLabel(s.league_ids, leagues)];
  if (s.followed_only) filters.push("followed teams only");
  if (s.source_ids.length > 0) filters.push(`${s.source_ids.length} automatic source${s.source_ids.length > 1 ? "s" : ""}`);
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-display text-base">{s.name}</span>
          {s.number != null && <Badge>#{s.number}</Badge>}
          {s.playing && <LiveBadge label="ON AIR" />}
          {!s.enabled && <Badge tone="warn">Disabled</Badge>}
          <span className="text-xs font-normal text-muted">{filters.join(" · ")}</span>
        </span>
      }
      actions={
        <>
          {s.enabled && <WatchButton channelId={s.channel_id} />}
          {admin && (
            <>
              <Button variant="ghost" onClick={onEdit}>
                Edit
              </Button>
              <Button
                variant="ghost"
                disabled={remove.isPending}
                onClick={() => {
                  if (window.confirm(`Delete ${s.name}? Its channel goes away from every output.`)) remove.mutate(s.channel_id);
                }}
              >
                Delete
              </Button>
            </>
          )}
        </>
      }
    >
      <ErrorText error={remove.error ?? lock.error} />
      {now ? (
        <div className="mb-4 rounded-xl border border-accent-line bg-accent-soft/40 px-4 py-3">
          <div className="text-[11px] font-semibold uppercase tracking-wide text-accent-fg">On screen now</div>
          <div className="mt-0.5 font-display text-lg text-strong">{now.name}</div>
          <div className="mt-0.5 text-sm text-muted">
            {[now.league, now.clock, s.on_air_since ? `since ${relativeTime(s.on_air_since)}` : "", s.cuts > 0 ? `${s.cuts} cut${s.cuts > 1 ? "s" : ""}` : ""]
              .filter(Boolean)
              .join(" · ")}
          </div>
        </div>
      ) : (
        <p className="mb-3 text-sm text-muted">
          {s.games.length > 0
            ? "Nobody is watching it right now. Watching starts on the top game below."
            : "No games in progress for this channel. It shows a game as soon as one starts."}
        </p>
      )}
      {s.locked_event_id > 0 && (
        <div className="mb-3 flex items-center gap-2 text-sm text-muted">
          <Badge tone="warn">Locked</Badge>
          It stays on {s.games.find((g) => g.event_id === s.locked_event_id)?.name ?? "one game"} until that game ends.
          {admin && (
            <Button variant="ghost" disabled={lock.isPending} onClick={() => lock.mutate({ id: s.channel_id, eventId: 0 })}>
              Unlock
            </Button>
          )}
        </div>
      )}
      {s.games.length > 0 && (
        <ol className="divide-y divide-border overflow-hidden rounded-lg border border-border">
          {s.games.map((g, i) => (
            <GameRow
              key={g.event_id}
              g={g}
              rank={i + 1}
              onAir={g.event_id === s.on_air_event_id && s.playing}
              locked={g.event_id === s.locked_event_id}
              spoilerFree={spoilerFree}
              onLock={admin ? () => lock.mutate({ id: s.channel_id, eventId: g.event_id }) : undefined}
            />
          ))}
        </ol>
      )}
    </Card>
  );
}

function GameRow({
  g,
  rank,
  onAir,
  locked,
  spoilerFree,
  onLock,
}: {
  g: RedZoneGame;
  rank: number;
  onAir: boolean;
  locked: boolean;
  spoilerFree: boolean;
  onLock?: () => void;
}) {
  const reasons = reasonsFor(g, spoilerFree);
  return (
    <li className={`flex flex-wrap items-center gap-3 px-3 py-2 text-sm ${onAir ? "bg-accent-soft/30" : ""}`}>
      <span className="w-5 text-right text-xs tabular-nums text-muted">{rank}</span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="truncate text-strong">{g.name}</span>
          {onAir && <LiveBadge label="ON SCREEN" />}
          {g.moment && <Badge tone="bad">{g.reasons.find((r) => r.moment)?.text ?? "Big moment"}</Badge>}
          {g.break && <Badge>Break</Badge>}
          {g.followed && <Badge tone="ok">Following</Badge>}
        </div>
        <div className="truncate text-xs text-muted">{[g.league, g.clock, ...reasons.filter((r) => !g.reasons.find((x) => x.text === r)?.moment)].filter(Boolean).join(" · ")}</div>
      </div>
      {!spoilerFree && (
        <div className="hidden w-28 items-center gap-2 @[40rem]:flex" title="How exciting it is right now">
          <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-field">
            <div className="h-full rounded-full bg-accent" style={{ width: `${excitement(g.score)}%` }} />
          </div>
          <span className="w-7 text-right text-xs tabular-nums text-muted">{excitement(g.score)}</span>
        </div>
      )}
      <div className="flex items-center gap-1">
        {onLock && !locked && (
          <Button variant="ghost" onClick={onLock} title="Stay on this game until it ends">
            Lock
          </Button>
        )}
        {g.channel_id > 0 && <WatchButton channelId={g.channel_id} compact ghost />}
      </div>
    </li>
  );
}

function Editor({ s, onClose }: { s: RedZoneStatus | null; onClose: () => void }) {
  const leagues = useLeagues();
  const sources = useAutoSources();
  const save = useSaveRedZone();
  const [name, setName] = useState(s?.name ?? "RedZone");
  const [number, setNumber] = useState(s?.number != null ? String(s.number) : "");
  const [leagueIds, setLeagueIds] = useState<number[]>(s?.league_ids ?? []);
  const [sourceIds, setSourceIds] = useState<number[]>(s?.source_ids ?? []);
  const [followed, setFollowed] = useState(s?.followed_only ?? false);
  const [dwell, setDwell] = useState(s?.min_dwell_seconds ?? 120);
  const teamLeagues = (leagues.data ?? []).filter((l) => l.kind === "team" && l.enabled);
  const toggle = (list: number[], id: number, on: boolean) => (on ? [...list, id] : list.filter((x) => x !== id));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const input: RedZoneInput = { name, league_ids: leagueIds, source_ids: sourceIds, followed_only: followed, min_dwell_seconds: dwell };
    if (number.trim() !== "") input.number = Number(number);
    save.mutate({ id: s?.channel_id, input }, { onSuccess: onClose });
  };
  return (
    <Modal title={s ? `Edit ${s.name}` : "New RedZone channel"} onClose={onClose}>
      <form onSubmit={submit} className="space-y-4">
        <div className="grid grid-cols-[1fr_8rem] gap-3">
          <Field label="Name">
            <Input value={name} onChange={(e) => setName(e.target.value)} required />
          </Field>
          <Field label="Number" hint="Empty: the next free one">
            <Input type="number" min={1} value={number} onChange={(e) => setNumber(e.target.value)} />
          </Field>
        </div>
        <Field label="Leagues" hint="Games of these leagues only, for example NFL only or NHL only. None ticked: every league.">
          {teamLeagues.length === 0 ? (
            <p className="text-sm text-muted">No team leagues yet: add them under Sports leagues.</p>
          ) : (
            <div className="grid max-h-48 grid-cols-2 gap-1 overflow-y-auto rounded-lg border border-border bg-field p-2">
              {teamLeagues.map((l) => (
                <Checkbox
                  key={l.id}
                  label={l.abbreviation ? `${l.abbreviation} · ${l.name}` : l.name}
                  checked={leagueIds.includes(l.id)}
                  onChange={(on) => setLeagueIds(toggle(leagueIds, l.id, on))}
                />
              ))}
            </div>
          )}
        </Field>
        {(sources.data?.length ?? 0) > 0 && (
          <Field label="Automatic channel sources" hint="Only play event channels these sources made. None ticked: any.">
            <div className="grid max-h-40 grid-cols-2 gap-1 overflow-y-auto rounded-lg border border-border bg-field p-2">
              {sources.data?.map((src) => (
                <Checkbox
                  key={src.id}
                  label={src.name}
                  checked={sourceIds.includes(src.id)}
                  onChange={(on) => setSourceIds(toggle(sourceIds, src.id, on))}
                />
              ))}
            </div>
          </Field>
        )}
        <Checkbox label="Only games of teams or leagues someone follows" checked={followed} onChange={setFollowed} />
        <Field label="Stay on a game at least" hint="Before a calmer switch. Big moments elsewhere (a red zone trip, overtime) can cut in after 30 seconds.">
          <Select value={dwell} onChange={(e) => setDwell(Number(e.target.value))}>
            {DWELL_OPTIONS.map((o) => (
              <option key={o.v} value={o.v}>
                {o.label}
              </option>
            ))}
          </Select>
        </Field>
        <ErrorText error={save.error} />
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {s ? "Save" : "Create"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
