import { useEffect } from "react";
import { Link, useParams } from "react-router";
import { useChannel, useGuide, useMyOutputs } from "../api/queries";
import { LivePlayer } from "../components/LivePlayer";
import { Badge, ErrorText, LiveBadge, Logo } from "../components/ui";
import { useDock } from "../lib/dock";
import { formatRange, isAiring } from "../lib/guide";
import { playLinks } from "../lib/play";
import { useUser } from "../lib/user";

/** useOnlyPlayer closes the floating player: this page plays instead, so
 * the same user doesn't hold two streams. */
function useOnlyPlayer() {
  const { close } = useDock();
  useEffect(close, [close]);
}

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
        <LiveBadge />
        {c && <Logo src={c.logo_url} name={c.name} />}
        <h1 className="font-display text-2xl font-bold tracking-tight text-strong">
          {c?.number != null && <span className="mr-2 tabular-nums text-muted">{c.number}</span>}
          {c?.name ?? "Channel"}
        </h1>
        {c?.group_name && <Badge>{c.group_name}</Badge>}
        {c && !c.enabled && <Badge tone="warn">Disabled</Badge>}
        <div className="ml-auto flex items-center gap-3 text-sm">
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
      <LivePlayer channelId={id} externalHref={external} />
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
              {airing && <span className="mr-1.5 rounded bg-live px-1 text-[10px] font-semibold text-white">NOW</span>}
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
        <LiveBadge />
        <h1 className="font-display text-2xl font-bold tracking-tight text-strong">Event feed</h1>
        <Link to="/sports" className="ml-auto text-sm text-muted hover:text-fg">
          Back to schedule
        </Link>
      </div>
      <LivePlayer channelId={0} streamId={id} />
    </section>
  );
}
