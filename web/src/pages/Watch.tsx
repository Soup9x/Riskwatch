import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useChannel, useGuide, useMyOutputs } from "../api/queries";
import { CastButtons, CastView } from "../components/Cast";
import { ChannelSwitcher } from "../components/ChannelSwitcher";
import { BackIcon, SwitchIcon } from "../components/icons";
import { LivePlayer } from "../components/LivePlayer";
import { Badge, ErrorText, LiveBadge, Logo } from "../components/ui";
import { useDock, watchPath, type DockTarget } from "../lib/dock";
import { formatRange, isAiring } from "../lib/guide";
import { playLinks } from "../lib/play";
import { useUser } from "../lib/user";

/** useOnlyPlayer closes the floating player: this page plays instead, so
 * the same user doesn't hold two streams. */
function useOnlyPlayer() {
  const { close } = useDock();
  useEffect(close, [close]);
}

/** SwitchButton opens the channel switcher over the pop-out page: other
 * feeds of the game, other live games, any channel. */
function SwitchButton({ current }: { current: DockTarget }) {
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="inline-flex items-center gap-1.5 rounded-full border border-accent-line px-3 py-1 text-sm font-medium text-accent-fg hover:bg-accent-soft"
      >
        <SwitchIcon size={14} /> Switch
      </button>
      {open && (
        <div className="fixed inset-0 z-40 flex items-center justify-center bg-black/70 p-4 sm:p-8" onMouseDown={() => setOpen(false)}>
          <div className="flex max-h-[85vh] w-full max-w-xl flex-col" onMouseDown={(e) => e.stopPropagation()}>
            <ChannelSwitcher
              heading="Switch channel or feed"
              current={current}
              playing={[current]}
              onClose={() => setOpen(false)}
              onPick={(t) => {
                setOpen(false);
                void navigate(watchPath(t));
              }}
            />
          </div>
        </div>
      )}
    </>
  );
}

/** BackButton goes back to the page the player was opened from, or home.
 * The installed iPhone app has no browser back button. */
function BackButton() {
  const navigate = useNavigate();
  const idx = (history.state as { idx?: number } | null)?.idx ?? 0;
  return (
    <button
      type="button"
      onClick={() => void (idx > 0 ? navigate(-1) : navigate("/"))}
      className="-ml-2 inline-flex rounded-full p-2 text-muted hover:bg-panel-hover hover:text-strong"
      title="Back"
      aria-label="Back"
    >
      <BackIcon size={20} />
    </button>
  );
}

const castBtn = "inline-flex rounded-full border border-accent-line p-1.5 text-accent-fg hover:bg-accent-soft";

/** WatchPage plays one channel live in the browser, with what's on now. It
 * is also where the floating player's "open in a new tab" goes. */
export default function WatchPage() {
  useOnlyPlayer();
  const id = Number(useParams().id);
  const valid = Number.isInteger(id) && id > 0;
  const channel = useChannel(valid ? id : null);
  const out = useMyOutputs();
  const user = useUser();
  const external = out.data ? playLinks(out.data.stream_url_template, id).playlist : undefined;

  if (!valid) return <p className="text-sm text-muted">No such channel.</p>;
  const c = channel.data;
  return (
    <section className="mx-auto flex max-w-7xl flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <BackButton />
        <LiveBadge />
        {c && <Logo src={c.logo_url} name={c.name} />}
        <h1 className="font-display text-2xl font-bold tracking-tight text-strong">
          {c?.number != null && <span className="mr-2 tabular-nums text-muted">{c.number}</span>}
          {c?.name ?? "Channel"}
        </h1>
        {c?.group_name && <Badge>{c.group_name}</Badge>}
        {c && !c.enabled && <Badge tone="warn">Disabled</Badge>}
        <div className="ml-auto flex flex-wrap items-center gap-3 text-sm whitespace-nowrap">
          <CastButtons target={{ kind: "channel", id }} title={c?.name ?? "Channel"} className={castBtn} />
          <SwitchButton current={{ kind: "channel", id }} />
          {external && (
            <a href={external} className="text-muted hover:text-fg" title="Opens the live channel in VLC, IINA, mpv or similar">
              Open in external player
            </a>
          )}
          {user.role === "admin" && (
            <Link to={`/channels?channel=${id}`} className="text-muted hover:text-fg">
              Edit channel
            </Link>
          )}
        </div>
      </div>
      <ErrorText error={channel.error} />
      <CastView target={{ kind: "channel", id }}>
        <LivePlayer channelId={id} externalHref={external} />
      </CastView>
      {c && <NowNext channelId={id} name={c.name} />}
      {user.max_streams > 0 && (
        <p className="text-xs text-muted">
          This counts toward your limit of {user.max_streams} stream{user.max_streams === 1 ? "" : "s"} at once. Leaving this page stops it.
        </p>
      )}
    </section>
  );
}

/** NowNext shows the programme on now and the next two. */
function NowNext({ channelId, name }: { channelId: number; name: string }) {
  const guide = useGuide({ q: name, hours: 6, limit: 50 });
  const row = guide.data?.channels.find((r) => r.channel_id === channelId);
  if (!row) return null;
  const now = new Date();
  const upcoming = row.programmes.filter((p) => new Date(p.stop) > now).slice(0, 3);
  if (upcoming.length === 0) return null;
  return (
    <ul className="flex flex-col gap-1.5 rounded-2xl border border-border bg-panel p-4 text-sm">
      {upcoming.map((p) => {
        const airing = isAiring(p.start, p.stop, now);
        return (
          <li key={`${p.start}-${p.title}`} className="flex items-baseline gap-3">
            <span className="w-44 shrink-0 text-xs tabular-nums text-muted">{formatRange(p.start, p.stop)}</span>
            <span className={`min-w-0 truncate ${airing ? "font-medium" : "text-muted"} ${p.dummy ? "italic" : ""}`}>
              {airing && <span className="mr-1.5 rounded bg-live px-1 text-[10px] font-semibold text-on-accent">NOW</span>}
              {p.title}
              {p.sub_title && <span className="text-muted"> · {p.sub_title}</span>}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

/** StreamWatchPage plays one provider feed of a sports event, e.g. a driver cam. */
export function StreamWatchPage() {
  useOnlyPlayer();
  const id = Number(useParams().id);
  const valid = Number.isInteger(id) && id > 0;
  if (!valid) return <p className="text-sm text-muted">No such stream.</p>;
  return (
    <section className="mx-auto flex max-w-7xl flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <BackButton />
        <LiveBadge />
        <h1 className="font-display text-2xl font-bold tracking-tight text-strong">Event feed</h1>
        <span className="ml-auto flex items-center gap-2">
          <CastButtons target={{ kind: "stream", id }} title="Event feed" className={castBtn} />
          <SwitchButton current={{ kind: "stream", id }} />
        </span>
        <Link to="/sports" className="text-sm text-muted hover:text-fg">
          Back to schedule
        </Link>
      </div>
      <CastView target={{ kind: "stream", id }}>
        <LivePlayer channelId={0} streamId={id} />
      </CastView>
    </section>
  );
}
