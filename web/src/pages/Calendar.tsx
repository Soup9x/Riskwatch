import { useMemo, useState } from "react";
import { useSearchParams } from "react-router";
import { useLeagues, useMyOutputs, useMySports, useSportsEvents } from "../api/queries";
import type { SportsEvent } from "../api/types";
import { EventRow, NoLeagues } from "../components/sports";
import { useOpenEvent, useSpoilerFree } from "../lib/sportsHooks";
import { Button, CopyField, ErrorText, Modal, PageHeader, Select, Toggle } from "../components/ui";
import { dayKey, dayLabel, eventSubtitle, eventTitle, isLive, localDayStart, monthGrid, startLabel, weekStartDay } from "../lib/sports";

const DAY = 86_400_000;

/** Calendar: a month of games and sessions, a day's agenda, and a feed for calendar apps. */
export default function CalendarPage() {
  const [params, setParams] = useSearchParams();
  const leagues = useLeagues();
  const mine = useMySports();
  const spoilerFree = useSpoilerFree();
  const open = useOpenEvent();
  const today = dayKey(new Date().toISOString());
  const [month, setMonth] = useState(() => {
    const d = new Date();
    return { y: d.getFullYear(), m: d.getMonth() };
  });
  const [selected, setSelected] = useState(today);
  const [leagueId, setLeagueId] = useState<number | "">("");
  const [subscribe, setSubscribe] = useState(false);
  const hasFollows = !!mine.data && mine.data.teams.length + mine.data.leagues.length > 0;
  const onlyMine = params.get("mine") === "1" && hasFollows;
  const setMine = (v: boolean) => {
    const next = new URLSearchParams(params);
    if (v) next.set("mine", "1");
    else next.delete("mine");
    setParams(next, { replace: true });
  };

  const weekStart = useMemo(() => weekStartDay(), []);
  const weeks = useMemo(() => monthGrid(month.y, month.m, weekStart), [month, weekStart]);
  const first = weeks[0]![0]!;
  const last = weeks[weeks.length - 1]![6]!;
  const events = useSportsEvents({
    from: localDayStart(first).toISOString(),
    to: new Date(localDayStart(last).getTime() + DAY).toISOString(),
    league_id: leagueId || undefined,
    followed: onlyMine || undefined,
    limit: 1000,
  });
  const byDay = useMemo(() => {
    const m = new Map<string, SportsEvent[]>();
    for (const e of events.data?.items ?? []) {
      const k = dayKey(e.start_at);
      m.set(k, [...(m.get(k) ?? []), e]);
    }
    return m;
  }, [events.data]);

  const shift = (n: number) => setMonth(({ y, m }) => ({ y: y + Math.floor((m + n) / 12), m: (((m + n) % 12) + 12) % 12 }));
  const goToday = () => {
    const d = new Date();
    setMonth({ y: d.getFullYear(), m: d.getMonth() });
    setSelected(today);
  };
  const title = new Date(month.y, month.m, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" });
  const dayEvents = byDay.get(selected) ?? [];

  return (
    <section className="flex flex-col gap-5">
      <PageHeader
        title="Calendar"
        subtitle="Games and race sessions by day, in your time zone."
        actions={
          <>
            {hasFollows && (
              <Toggle
                options={[
                  { v: false, label: "All" },
                  { v: true, label: "My teams" },
                ]}
                value={onlyMine}
                onChange={setMine}
              />
            )}
            <Select value={leagueId} onChange={(e) => setLeagueId(e.target.value ? Number(e.target.value) : "")} aria-label="League">
              <option value="">All leagues</option>
              {leagues.data?.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.name}
                </option>
              ))}
            </Select>
            <Button variant="primary" onClick={() => setSubscribe(true)}>
              Add to my calendar
            </Button>
          </>
        }
      />
      <ErrorText error={events.error ?? leagues.error} />
      {leagues.data?.length === 0 && <NoLeagues />}

      <div className="grid gap-5 2xl:grid-cols-[minmax(0,1fr)_30rem]">
        <div className="rounded-2xl border border-border bg-panel">
          <div className="flex items-center gap-2 border-b border-border px-4 py-3">
            <h2 className="font-display text-lg font-bold text-strong">{title}</h2>
            <span className="ml-auto flex gap-1">
              <Button variant="ghost" onClick={() => shift(-1)} aria-label="Previous month">
                ‹
              </Button>
              <Button onClick={goToday}>Today</Button>
              <Button variant="ghost" onClick={() => shift(1)} aria-label="Next month">
                ›
              </Button>
            </span>
          </div>
          <div className="grid grid-cols-7 border-b border-border text-center text-[11px] font-semibold uppercase tracking-wide text-muted">
            {weeks[0]!.map((d) => (
              <div key={d} className="py-2">
                {localDayStart(d).toLocaleDateString(undefined, { weekday: "short" })}
              </div>
            ))}
          </div>
          <div className="grid grid-cols-7">
            {weeks.flat().map((d) => {
              const list = byDay.get(d) ?? [];
              const inMonth = Number(d.slice(5, 7)) - 1 === month.m;
              const sel = d === selected;
              return (
                <button
                  key={d}
                  type="button"
                  onClick={() => setSelected(d)}
                  className={`flex min-h-24 flex-col gap-1 border-r border-b border-border p-1.5 text-left transition-colors last:border-r-0 hover:bg-panel-hover ${
                    sel ? "bg-accent-soft ring-1 ring-accent-line ring-inset" : ""
                  } ${inMonth ? "" : "opacity-45"}`}
                >
                  <span
                    className={`self-end rounded-full px-1.5 text-xs tabular-nums ${d === today ? "bg-accent font-bold text-white" : "text-muted"}`}
                  >
                    {Number(d.slice(8))}
                  </span>
                  {list.slice(0, 3).map((e) => (
                    <span
                      key={e.id}
                      className={`truncate rounded px-1 py-px text-[11px] ${isLive(e) ? "bg-live/20 text-accent-fg" : "bg-panel-hover text-fg/90"}`}
                      title={`${startLabel(e)} ${eventTitle(e)} ${eventSubtitle(e)}`}
                    >
                      <span className="text-muted tabular-nums">{e.time_tbd ? "" : startLabel(e).replace(/:00| /g, "")} </span>
                      {shortTitle(e)}
                    </span>
                  ))}
                  {list.length > 3 && <span className="px-1 text-[11px] text-muted">+{list.length - 3} more</span>}
                </button>
              );
            })}
          </div>
        </div>

        <div className="flex flex-col gap-2">
          <h2 className="font-display text-lg font-bold text-strong">
            {dayLabel(selected)}
            <span className="ml-2 text-sm font-normal text-muted">
              {localDayStart(selected).toLocaleDateString(undefined, { month: "long", day: "numeric" })}
            </span>
          </h2>
          {dayEvents.length === 0 ? (
            <p className="text-sm text-muted">Nothing scheduled.</p>
          ) : (
            <div className="divide-y divide-border overflow-hidden rounded-2xl border border-border bg-panel">
              {dayEvents.map((e) => (
                <EventRow key={e.id} e={e} spoilerFree={spoilerFree} onOpen={open} compact />
              ))}
            </div>
          )}
        </div>
      </div>
      {subscribe && <SubscribeModal onClose={() => setSubscribe(false)} />}
    </section>
  );
}

/** shortTitle fits a calendar cell: "AWH @ HMO", "F1 Qualifying". */
function shortTitle(e: SportsEvent): string {
  if (e.meeting && e.session_label) return `${e.league_abbreviation || e.meeting} ${e.session_label}`;
  if (e.home && e.away && e.source !== "provider") {
    const n = (t: { abbreviation: string; short_name: string; name: string }) => t.abbreviation || t.short_name || t.name;
    return `${n(e.away)} @ ${n(e.home)}`;
  }
  return e.short_name || e.name;
}

function SubscribeModal({ onClose }: { onClose: () => void }) {
  const out = useMyOutputs();
  const url = out.data?.calendar_url ?? "";
  return (
    <Modal title="Add games to your calendar" onClose={onClose}>
      <p className="mb-4 text-sm text-muted">
        Subscribe to this address in Google Calendar (Other calendars → From URL), Apple Calendar (File → New Calendar
        Subscription) or Outlook (Add calendar → Subscribe from web). It updates by itself and lists the teams and series you
        follow, or everything when you follow nothing. It contains your private token, like your playlist URLs.
      </p>
      <ErrorText error={out.error} />
      {url && (
        <div className="flex flex-col gap-3">
          <CopyField label="My teams" value={url} />
          <CopyField label="Every league" value={`${url}?scope=all`} />
        </div>
      )}
    </Modal>
  );
}
