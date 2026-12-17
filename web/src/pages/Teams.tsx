import { useMemo, useState } from "react";
import { Link } from "react-router";
import {
  useLeagues,
  useMySports,
  useSportsEvents,
  useSportsTeams,
  useUpdateMySports,
} from "../api/queries";
import { EventRow, FollowButton, NoLeagues } from "../components/sports";
import { RemindersCard } from "../components/Reminders";
import { useOpenEvent, useSpoilerFree } from "../lib/sportsHooks";
import {
  Card,
  Checkbox,
  Empty,
  ErrorText,
  Input,
  Logo,
  PageHeader,
  Select,
} from "../components/ui";
import { dayLabel, groupByDay, localDayStart } from "../lib/sports";
import { useDebounced } from "../lib/useDebounced";
import { useMinute } from "../lib/useMinute";

const DAY = 86_400_000;

/** My teams: follow teams and whole leagues, see their next games, and set spoiler-free mode. */
export default function TeamsPage() {
  const leagues = useLeagues();
  const mine = useMySports();
  const update = useUpdateMySports();
  const spoilerFree = useSpoilerFree();
  const open = useOpenEvent();
  const [leagueId, setLeagueId] = useState<number | "">("");
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim());
  const teams = useSportsTeams(
    { league_id: leagueId || undefined, q: query || undefined, limit: 300 },
    query !== "" || leagueId !== "",
  );
  const now = useMinute();
  const hour = Math.floor(now.getTime() / 3_600_000) * 3_600_000;
  const win = useMemo(
    () => ({
      from: new Date(hour - 6 * 3_600_000).toISOString(),
      to: new Date(hour + 21 * DAY).toISOString(),
    }),
    [hour],
  );
  const hasFollows =
    !!mine.data && mine.data.teams.length + mine.data.leagues.length > 0;
  const upcoming = useSportsEvents({ ...win, followed: true, limit: 40 });
  const leagueChips = useMemo(
    () => groupLeagues(leagues.data ?? []),
    [leagues.data],
  );
  const followedLeagues = useMemo(() => {
    const seen = new Set<string>();
    return (mine.data?.leagues ?? []).flatMap((l) => {
      const key = leagueLabel(l).toLowerCase();
      if (seen.has(key)) return [];
      seen.add(key);
      return [
        {
          l,
          ids: leagueChips.find((g) => g.label.toLowerCase() === key)?.ids ?? [
            l.id,
          ],
        },
      ];
    });
  }, [mine.data, leagueChips]);
  const teamLeagues = (leagues.data ?? []).filter(
    (l) => l.kind === "team" && l.team_count > 0,
  );

  return (
    <section className="@container flex flex-col gap-6">
      <PageHeader
        title="My teams"
        subtitle="Follow teams and whole series. They come first on Live Events, fill your calendar and can remind you before they play."
      />
      <ErrorText error={leagues.error ?? mine.error ?? update.error} />
      {leagues.data?.length === 0 && <NoLeagues />}

      {/*
        Wide screens: Following | Coming up | Find, side by side. Medium:
        Following over Coming up, Find beside them (sticky). Coming up
        scrolls in its own box, so a long list doesn't stretch the page.
      */}
      <div className="grid items-start gap-6 @5xl:grid-cols-2 @[110rem]:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(0,1.1fr)]">
        <div className="flex min-w-0 flex-col gap-6">
          <Card
            title={
              <span>
                Following
                {hasFollows && (
                  <span className="ml-2 text-xs font-normal tabular-nums text-muted">
                    {followedLeagues.length + (mine.data?.teams.length ?? 0)}
                  </span>
                )}
              </span>
            }
          >
            {mine.data && !hasFollows && (
              <p className="text-sm text-muted">
                Nothing yet. Pick teams or series in Find teams and series.
              </p>
            )}
            {mine.data && hasFollows && (
              <div className="@container">
                <ul className="grid gap-1.5 @md:grid-cols-2">
                  {followedLeagues.map(({ l, ids }) => (
                    <li
                      key={`l${l.id}`}
                      className="flex min-w-0 items-center gap-2.5 rounded-xl border border-border bg-field px-2.5 py-1.5"
                    >
                      <Logo src={l.logo_url} name={l.abbreviation || l.name} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-sm font-medium text-strong">
                          {l.name}
                        </div>
                        <div className="truncate text-xs text-muted">
                          whole {l.kind === "motorsport" ? "series" : "league"}
                        </div>
                      </div>
                      <FollowButton
                        kind="league"
                        id={l.id}
                        ids={ids}
                        label=""
                      />
                    </li>
                  ))}
                  {mine.data.teams.map((t) => (
                    <li
                      key={`t${t.id}`}
                      className="flex min-w-0 items-center gap-2.5 rounded-xl border border-border bg-field px-2.5 py-1.5"
                    >
                      <Logo src={t.logo_url} name={t.abbreviation || t.name} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-sm font-medium text-strong">
                          {t.name}
                        </div>
                        <div className="truncate text-xs text-muted">
                          {t.league_name}
                        </div>
                      </div>
                      <FollowButton kind="team" id={t.id} label="" />
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {mine.data && (
              <div className="mt-4 border-t border-border pt-4">
                <Checkbox
                  label="Spoiler-free: hide scores and results"
                  checked={mine.data.spoiler_free}
                  onChange={(v) => update.mutate({ spoiler_free: v })}
                />
                <p className="mt-1 pl-6 text-xs text-muted">
                  Ended games say only "Ended". You can still reveal one score
                  at a time. Your calendar feed follows this too.
                </p>
              </div>
            )}
          </Card>
          <RemindersCard />
        </div>

        {hasFollows && (
          <Card
            className="min-w-0 @[110rem]:col-start-2 @[110rem]:row-start-1"
            title={
              <span>
                Coming up
                {upcoming.data && (
                  <span className="ml-2 text-xs font-normal tabular-nums text-muted">
                    {upcoming.data.items.length}
                  </span>
                )}
              </span>
            }
            actions={
              <Link
                to="/calendar?mine=1"
                className="text-xs text-muted hover:text-fg"
              >
                Calendar
              </Link>
            }
          >
            <ErrorText error={upcoming.error} />
            {upcoming.data?.items.length === 0 && (
              <p className="text-sm text-muted">
                Nothing in the next three weeks.
              </p>
            )}
            <div className="-mx-5 -my-2 max-h-[70vh] overflow-y-auto">
              {groupByDay(upcoming.data?.items ?? []).map((g) => (
                <div key={g.day}>
                  <div className="sticky top-0 z-10 border-b border-border bg-panel/95 px-5 py-1.5 text-xs font-semibold text-strong backdrop-blur">
                    {dayLabel(g.day)}
                    <span className="ml-2 font-normal text-muted">
                      {localDayStart(g.day).toLocaleDateString(undefined, {
                        weekday: "short",
                        month: "short",
                        day: "numeric",
                      })}
                    </span>
                  </div>
                  <div className="divide-y divide-border">
                    {g.events.map((e) => (
                      <EventRow
                        key={e.id}
                        e={e}
                        spoilerFree={spoilerFree}
                        onOpen={open}
                      />
                    ))}
                  </div>
                </div>
              ))}
            </div>
          </Card>
        )}

        <div
          className={`min-w-0 @5xl:sticky @5xl:top-4 @5xl:col-start-2 @5xl:row-start-1 ${hasFollows ? "@5xl:row-span-2 @[110rem]:col-start-3 @[110rem]:row-span-1" : ""}`}
        >
          <Card title="Find teams and series">
            <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">
              Whole leagues and series
            </h3>
            <div className="mb-5 flex flex-wrap gap-1.5">
              {leagueChips.map((g) => (
                <span
                  key={g.label}
                  className="inline-flex items-center gap-1.5 rounded-full border border-border bg-field py-0.5 pr-0.5 pl-3 text-sm"
                >
                  {g.label}
                  <FollowButton
                    kind="league"
                    id={g.first}
                    ids={g.ids}
                    label=""
                  />
                </span>
              ))}
            </div>
            <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">
              Teams
            </h3>
            <div className="mb-3 flex flex-wrap gap-2">
              <Input
                value={q}
                onChange={(e) => setQ(e.target.value)}
                type="search"
                placeholder="Team or city…"
                className="min-w-0 flex-1"
              />
              <Select
                value={leagueId}
                onChange={(e) =>
                  setLeagueId(e.target.value ? Number(e.target.value) : "")
                }
                aria-label="League"
              >
                <option value="">All leagues</option>
                {teamLeagues.map((l) => (
                  <option key={l.id} value={l.id}>
                    {l.name}
                  </option>
                ))}
              </Select>
            </div>
            <ErrorText error={teams.error} />
            {query === "" && leagueId === "" && (
              <Empty>Type a name or pick a league to list its teams.</Empty>
            )}
            {teams.data &&
              (query !== "" || leagueId !== "") &&
              teams.data.length === 0 && <Empty>No teams match.</Empty>}
            {(query !== "" || leagueId !== "") && (
              <ul className="grid gap-1.5 md:grid-cols-2">
                {teams.data?.map((t) => (
                  <li
                    key={t.id}
                    className="flex items-center gap-2.5 rounded-xl border border-border bg-field px-3 py-2"
                  >
                    <Logo src={t.logo_url} name={t.abbreviation || t.name} />
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-sm font-medium text-strong">
                        {t.name}
                      </div>
                      <div className="truncate text-xs text-muted">
                        {t.league_name}
                      </div>
                    </div>
                    <FollowButton kind="team" id={t.id} />
                  </li>
                ))}
              </ul>
            )}
          </Card>
        </div>
      </div>
    </section>
  );
}

type LeagueLike = { id: number; name: string; abbreviation?: string | null };

function leagueLabel(l: LeagueLike): string {
  return l.abbreviation || l.name;
}

/** One chip per league name: the same league added from two sources (ESPN and the provider's listings) follows together. */
function groupLeagues(
  list: LeagueLike[],
): { label: string; first: number; ids: number[] }[] {
  const out: { label: string; first: number; ids: number[] }[] = [];
  const byKey = new Map<
    string,
    { label: string; first: number; ids: number[] }
  >();
  for (const l of list) {
    const label = leagueLabel(l);
    const key = label.toLowerCase();
    const g = byKey.get(key);
    if (g) g.ids.push(l.id);
    else {
      const ng = { label, first: l.id, ids: [l.id] };
      byKey.set(key, ng);
      out.push(ng);
    }
  }
  return out;
}
