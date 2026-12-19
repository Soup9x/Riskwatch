import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import { useChannelGroups, useGuide, useMyOutputs } from "../api/queries";
import type { GuideRow, Programme } from "../api/types";
import { Badge, Button, CopyField, Modal, Empty, ErrorText, Input, Logo, PageHeader, Select } from "../components/ui";
import { floorTo, formatClock, formatDay, formatRange, isAiring, MINUTE, place, progress, slots } from "../lib/guide";
import { playLinks } from "../lib/play";
import { useDebounced } from "../lib/useDebounced";
import { useUser } from "../lib/user";
import { WatchButton, WatchLink } from "../components/WatchButton";

const HOURS = 6;
const PX_PER_MIN = 4;
const CHANNEL_COL = 208;
const PAGE = 50;

/** useNow ticks every 30 seconds so the now-line and "on now" stay current. */
function useNow() {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 30_000);
    return () => clearInterval(t);
  }, []);
  return now;
}

export default function GuidePage() {
  const now = useNow();
  const [start, setStart] = useState(() => floorTo(new Date(Date.now() - 30 * MINUTE)));
  const [group, setGroup] = useState("all");
  const [q, setQ] = useState("");
  const query = useDebounced(q);
  const [offset, setOffset] = useState(0);
  const [open, setOpen] = useState<{ row: GuideRow; p: Programme } | null>(null);
  const scroller = useRef<HTMLDivElement>(null);

  const end = useMemo(() => new Date(start.getTime() + HOURS * 60 * MINUTE), [start]);
  const guide = useGuide({
    start: start.toISOString(),
    hours: HOURS,
    group_id: group !== "all" ? Number(group) : undefined,
    q: query || undefined,
    limit: PAGE,
    offset,
  });
  const groups = useChannelGroups();
  const rows = guide.data?.channels ?? [];
  const total = guide.data?.total ?? 0;
  const width = HOURS * 60 * PX_PER_MIN;
  const nowLeft = place(now, new Date(now.getTime() + MINUTE), start, end, PX_PER_MIN)?.left;

  const shift = (hours: number) => setStart((s) => new Date(s.getTime() + hours * 60 * MINUTE));
  const jumpNow = () => {
    setStart(floorTo(new Date(Date.now() - 30 * MINUTE)));
    scroller.current?.scrollTo({ left: 0 });
  };

  return (
    <section>
      <PageHeader
        title="Guide"
        subtitle={
          <>
            What&apos;s on, in your time zone. Select a channel to watch it live, or a programme for its details; Riskwatch never records.{" "}
            <Link to="/guide/matching" className="text-fg underline decoration-border underline-offset-2 hover:decoration-muted">
              Fix a channel&apos;s guide
            </Link>
          </>
        }
        actions={
          <>
            <Button onClick={() => shift(-3)} aria-label="Earlier">
              ◀ 3h
            </Button>
            <Button onClick={jumpNow}>Now</Button>
            <Button onClick={() => shift(3)} aria-label="Later">
              3h ▶
            </Button>
          </>
        }
      />
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <Input
          type="search"
          value={q}
          onChange={(e) => {
            setQ(e.target.value);
            setOffset(0);
          }}
          placeholder="Filter channels or guide names"
          className="min-w-64 flex-1"
        />
        <Select
          value={group}
          onChange={(e) => {
            setGroup(e.target.value);
            setOffset(0);
          }}
          aria-label="Group"
        >
          <option value="all">All groups</option>
          {groups.data?.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </Select>
        <span className="text-sm text-muted">{formatDay(start)}</span>
      </div>
      <ErrorText error={guide.error} />
      {rows.length === 0 && !guide.isPending ? (
        <Empty>
          {query || group !== "all" ? (
            "No channels match."
          ) : (
            <>
              No enabled channels yet. Build channels first, then add a guide under <Link to="/guide/sources" className="underline">Guide sources</Link>.
            </>
          )}
        </Empty>
      ) : (
        <div ref={scroller} className="relative max-h-[calc(100vh-12rem)] overflow-auto rounded-2xl border border-border bg-panel">
          <div style={{ width: CHANNEL_COL + width }} className="relative">
            {/* Time header */}
            <div className="sticky top-0 z-20 flex border-b border-border bg-panel">
              <div style={{ width: CHANNEL_COL }} className="sticky left-0 z-30 shrink-0 border-r border-border bg-panel px-3 py-1.5 text-xs text-muted">
                {total.toLocaleString()} channel{total === 1 ? "" : "s"}
              </div>
              {slots(start, HOURS).map((s) => (
                <div key={s.getTime()} style={{ width: 30 * PX_PER_MIN }} className="shrink-0 border-l border-border/60 px-2 py-1.5 text-xs text-muted">
                  {formatClock(s)}
                </div>
              ))}
            </div>
            {rows.map((row) => (
              <Row key={row.channel_id} row={row} start={start} end={end} now={now} onOpen={(p) => setOpen({ row, p })} />
            ))}
            {nowLeft !== undefined && (
              <div
                className="pointer-events-none absolute bottom-0 top-0 z-[5] w-0.5 bg-live/80"
                style={{ left: CHANNEL_COL + nowLeft }}
                aria-hidden
              />
            )}
          </div>
        </div>
      )}
      {total > PAGE && (
        <div className="mt-3 flex items-center justify-end gap-2 text-sm text-muted">
          {offset + 1}–{Math.min(offset + PAGE, total)} of {total.toLocaleString()}
          <Button disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>
            Previous
          </Button>
          <Button disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}>
            Next
          </Button>
        </div>
      )}
      {open && <ProgrammeDrawer row={open.row} p={open.p} now={now} onClose={() => setOpen(null)} />}
    </section>
  );
}

function Row({ row, start, end, now, onOpen }: { row: GuideRow; start: Date; end: Date; now: Date; onOpen: (p: Programme) => void }) {
  return (
    <div className="flex h-14 border-b border-border/60 last:border-b-0">
      <div
        style={{ width: CHANNEL_COL }}
        className="sticky left-0 z-10 flex shrink-0 items-center gap-2 border-r border-border bg-panel px-3"
        title={row.guide_channel_name ? `Guide: ${row.guide_channel_name}` : undefined}
      >
        <span className="w-8 shrink-0 text-right text-xs tabular-nums text-muted">{row.number ?? ""}</span>
        <WatchLink target={{ kind: "channel", id: row.channel_id }} className="group flex min-w-0 items-center gap-2" title={`Watch ${row.name} live`}>
          <Logo src={row.logo_url} name={row.name} />
          <span className="min-w-0 truncate text-sm group-hover:text-strong">{row.name}</span>
          <span className="hidden shrink-0 text-xs text-accent-fg group-hover:inline">▶</span>
        </WatchLink>
      </div>
      <div className="relative flex-1">
        {row.effective === "none" && <span className="absolute inset-y-0 left-3 flex items-center text-xs text-muted">No guide</span>}
        {row.effective === "guide" && row.programmes.length === 0 && (
          <span className="absolute inset-y-0 left-3 flex items-center text-xs text-muted">No listings in this window</span>
        )}
        {row.programmes.map((p) => {
          const pos = place(p.start, p.stop, start, end, PX_PER_MIN);
          if (!pos) return null;
          const airing = isAiring(p.start, p.stop, now);
          return (
            <button
              key={`${p.id}-${p.start}`}
              type="button"
              onClick={() => onOpen(p)}
              style={{ left: pos.left, width: Math.max(pos.width - 2, 2) }}
              className={`absolute inset-y-1 overflow-hidden rounded-lg border px-2.5 py-1 text-left transition-colors ${
                p.dummy
                  ? "border-dashed border-border bg-transparent text-muted hover:bg-panel-hover"
                  : airing
                    ? "border-accent-line bg-accent-soft text-strong hover:border-live/70"
                    : "border-transparent bg-field hover:bg-panel-hover"
              }`}
              title={`${p.title} · ${formatRange(p.start, p.stop)}`}
            >
              <div className="flex items-center gap-1 truncate text-[13px] leading-tight">
                {pos.clippedStart && <span className="text-muted">‹</span>}
                {p.is_live && <span className="rounded bg-live px-1 text-[10px] font-semibold text-on-accent">LIVE</span>}
                {p.is_new && !p.is_live && <span className="rounded bg-ok/20 px-1 text-[10px] font-semibold text-ok">NEW</span>}
                <span className={`truncate ${p.dummy ? "italic" : "font-medium"}`}>{p.title}</span>
              </div>
              <div className="truncate text-[11px] text-muted">
                {formatClock(p.start)}
                {p.sub_title && ` · ${p.sub_title}`}
              </div>
              {airing && !p.dummy && (
                <div className="absolute bottom-0 left-0 h-0.5 bg-live" style={{ width: `${progress(p.start, p.stop, now) * 100}%` }} />
              )}
            </button>
          );
        })}
      </div>
    </div>
  );
}

/** WatchChannel plays the channel now, in the browser or an external
 * player. There is no DVR: nothing here ever schedules or offers a
 * recording. */
function WatchChannel({ channelId, onWatch }: { channelId: number; onWatch: () => void }) {
  const out = useMyOutputs();
  const links = out.data ? playLinks(out.data.stream_url_template, channelId) : null;
  return (
    <div className="mt-2 flex flex-col gap-2 border-t border-border pt-3">
      <div className="flex flex-wrap items-center gap-2">
        <WatchButton channelId={channelId} onWatch={onWatch} />
        {links && (
          <a href={links.playlist} className="inline-flex items-center gap-1.5 rounded-xl border border-border bg-panel-hover px-2.5 py-1 text-sm font-medium hover:bg-border">
            Open in external player
          </a>
        )}
      </div>
      <span className="text-xs text-muted">Watch plays live in a window over the page. The external player option opens VLC, IINA, mpv or similar.</span>
      {links && <CopyField label="Stream URL" value={links.stream} />}
    </div>
  );
}

function ProgrammeDrawer({ row, p, now, onClose }: { row: GuideRow; p: Programme; now: Date; onClose: () => void }) {
  const airing = isAiring(p.start, p.stop, now);
  const isAdmin = useUser().role === "admin";
  return (
    <Modal title={p.title} onClose={onClose}>
      <div className="flex flex-col gap-3 text-sm">
        <div className="flex items-center gap-2">
          <Logo src={row.logo_url} name={row.name} />
          <span className="font-medium">
            {row.number != null && <span className="mr-1 tabular-nums text-muted">{row.number}</span>}
            {row.name}
          </span>
          {airing && <Badge tone="bad">On now</Badge>}
          {p.is_live && <Badge tone="bad">Live</Badge>}
          {p.is_new && <Badge tone="ok">New</Badge>}
          {p.dummy && <Badge title="This channel has no guide data, so Riskwatch shows placeholder blocks.">Placeholder</Badge>}
        </div>
        <div className="text-muted">
          {formatDay(p.start)} · {formatRange(p.start, p.stop)}
        </div>
        {p.sub_title && <div className="font-medium">{p.sub_title}</div>}
        {p.episode && <div className="text-muted">Episode {p.episode}</div>}
        {p.description && <p className="whitespace-pre-line leading-relaxed">{p.description}</p>}
        {p.categories.length > 0 && (
          <div className="flex flex-wrap gap-1">
            {p.categories.map((c) => (
              <Badge key={c}>{c}</Badge>
            ))}
          </div>
        )}
        {row.guide_channel_name && <div className="text-xs text-muted">Guide data from “{row.guide_channel_name}”.</div>}
        <WatchChannel channelId={row.channel_id} onWatch={onClose} />
        {isAdmin && (
          <div className="mt-2 border-t border-border pt-3 text-xs text-muted">
            Wrong listings? <Link to={`/guide/matching?q=${encodeURIComponent(row.name)}`} className="text-fg underline">Change this channel&apos;s guide</Link>.
          </div>
        )}
      </div>
    </Modal>
  );
}
