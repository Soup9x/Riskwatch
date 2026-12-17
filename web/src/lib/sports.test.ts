import { describe, expect, it } from "vitest";
import type { SportsEvent } from "../api/types";
import {
  countdown,
  byPopularity,
  cropBuckets,
  timeSlots,
  dayKey,
  dayLabel,
  eventSubtitle,
  eventTitle,
  groupByDay,
  groupByLeague,
  homeSections,
  hourBuckets,
  isWaiting,
  isWatchable,
  leagueCounts,
  isFollowed,
  isLive,
  isOver,
  monthGrid,
  scoreLine,
  startLabel,
  statusText,
} from "./sports";

function ev(over: Partial<SportsEvent>): SportsEvent {
  return {
    id: 1,
    league_id: 1,
    league_name: "L",
    league_abbreviation: "L",
    sport: "",
    source: "espn",
    kind: "team",
    name: "Hawks at Owls",
    short_name: "",
    start_at: "2026-12-16T00:00:00Z",
    end_at: null,
    time_tbd: false,
    status: "scheduled",
    status_detail: "",
    home: null,
    away: null,
    meeting: "",
    session: "",
    session_label: "",
    venue: "",
    city: "",
    country: "",
    season: "",
    round: "",
    removed: false,
    home_score: "",
    away_score: "",
    estimated_end: "2026-12-16T03:00:00Z",
    streams: [],
    channels: [],
    ...over,
  };
}

const team = (id: number, name: string) => ({ id, name, short_name: "", abbreviation: "", logo_url: "" });

describe("sports helpers", () => {
  it("groups by the user's calendar day", () => {
    const list = [
      ev({ id: 1, start_at: "2026-12-15T23:00:00Z" }),
      ev({ id: 2, start_at: "2026-12-16T03:00:00Z" }),
      ev({ id: 3, start_at: "2026-12-16T06:00:00Z" }),
    ];
    expect(groupByDay(list, "UTC").map((g) => [g.day, g.events.length])).toEqual([
      ["2026-12-15", 1],
      ["2026-12-16", 2],
    ]);
    // 7 PM and 10 PM Eastern on Dec 15 are the same day there.
    expect(groupByDay(list, "America/New_York").map((g) => [g.day, g.events.length])).toEqual([
      ["2026-12-15", 2],
      ["2026-12-16", 1],
    ]);
  });

  it("labels days relative to now", () => {
    const now = new Date("2026-12-15T12:00:00Z");
    expect(dayLabel("2026-12-15", now, "UTC")).toBe("Today");
    expect(dayLabel("2026-12-16", now, "UTC")).toBe("Tomorrow");
    expect(dayLabel("2026-12-14", now, "UTC")).toBe("Yesterday");
    expect(dayLabel("2026-12-20", now, "UTC")).toContain("20");
    expect(dayKey("2026-12-16T03:00:00Z", "America/Los_Angeles")).toBe("2026-12-15");
  });

  it("titles team games and motorsport sessions", () => {
    expect(eventTitle(ev({ home: team(1, "Owls"), away: team(2, "Hawks") }))).toBe("Hawks at Owls");
    const fp1 = ev({ kind: "motorsport", name: "Sample GP - Practice 1", meeting: "Sample GP", session: "practice_1", session_label: "Practice 1" });
    expect(eventTitle(fp1)).toBe("Sample GP");
    expect(eventSubtitle(fp1)).toBe("Practice 1");
    expect(eventTitle(ev({ name: "Open Championship" }))).toBe("Open Championship");
    expect(eventTitle(ev({ source: "provider", name: "Owls vs Hawks", home: team(1, "Owls"), away: team(2, "Hawks") }))).toBe(
      "Owls vs Hawks",
    );
    expect(eventSubtitle(ev({}))).toBe("");
  });

  it("shows TBD when only the day is known", () => {
    expect(startLabel(ev({ time_tbd: true }))).toBe("TBD");
    expect(startLabel(ev({}), "UTC")).toMatch(/12:00/);
  });
});

describe("M6 helpers", () => {
  const start = "2026-12-16T00:00:00Z";
  const at = (iso: string) => new Date(iso);

  it("knows what is live and over", () => {
    const e = ev({ start_at: start, estimated_end: "2026-12-16T03:00:00Z" });
    expect(isLive(e, at("2026-12-15T23:59:00Z"))).toBe(false);
    expect(isLive(e, at("2026-12-16T01:00:00Z"))).toBe(true);
    expect(isLive(e, at("2026-12-16T03:00:00Z"))).toBe(false);
    expect(isOver(e, at("2026-12-16T03:00:00Z"))).toBe(true);
    // A "live" status is trusted past the estimated end (overtime), but not for hours.
    const live = ev({ status: "live", start_at: start, estimated_end: "2026-12-16T03:00:00Z" });
    expect(isLive(live, at("2026-12-16T05:00:00Z"))).toBe(true);
    expect(isOver(live, at("2026-12-16T05:00:00Z"))).toBe(false);
    expect(isLive(live, at("2026-12-16T06:30:00Z"))).toBe(false);
    expect(isOver(live, at("2026-12-16T06:30:00Z"))).toBe(true);
    expect(isLive(ev({ time_tbd: true }), at("2026-12-16T01:00:00Z"))).toBe(false);
    expect(isOver(ev({ status: "final" }), at("2026-12-15T00:00:00Z"))).toBe(true);
  });

  it("sorts the home page", () => {
    const now = at("2026-12-15T20:00:00Z");
    const mk = (id: number, s: string, over: Partial<SportsEvent> = {}) =>
      ev({ id, start_at: s, estimated_end: new Date(new Date(s).getTime() + 3 * 3_600_000).toISOString(), ...over });
    const s = homeSections(
      [
        mk(1, "2026-12-15T19:00:00Z"),
        mk(2, "2026-12-15T21:30:00Z"),
        mk(3, "2026-12-15T23:30:00Z"),
        mk(4, "2026-12-17T01:00:00Z"),
        mk(5, "2026-12-15T10:00:00Z", { status: "final" }),
        mk(6, "2026-12-15T20:30:00Z", { status: "postponed" }),
      ],
      now,
      3,
      "UTC",
    );
    expect(s.live.map((e) => e.id)).toEqual([1]);
    expect(s.soon.map((e) => e.id)).toEqual([2]);
    expect(s.today.map((e) => e.id)).toEqual([3]);
    expect(s.next.map((e) => e.id)).toEqual([4]);
  });

  it("filters followed teams and leagues", () => {
    const e = ev({ league_id: 5, home: team(1, "Owls"), away: team(2, "Hawks") });
    expect(isFollowed(e, { teams: [{ id: 2 }], leagues: [] })).toBe(true);
    expect(isFollowed(e, { teams: [], leagues: [{ id: 5 }] })).toBe(true);
    expect(isFollowed(e, { teams: [{ id: 3 }], leagues: [{ id: 6 }] })).toBe(false);
    expect(isFollowed(e, undefined)).toBe(false);
  });

  it("hides results in spoiler-free mode", () => {
    const e = ev({ status: "final", status_detail: "Final/OT", home: team(1, "Owls"), away: team(2, "Hawks"), home_score: "3", away_score: "2" });
    expect(scoreLine(e, false)).toBe("Hawks 2 · Owls 3");
    expect(scoreLine(e, true)).toBe("");
    expect(statusText(e, true)).toBe("Ended");
    expect(statusText(e, false)).toBe("Final/OT");
    expect(statusText(ev({ status: "live", status_detail: "3rd 4:12" }), true)).toBe("Live");
    expect(statusText(ev({ status: "canceled" }), true)).toBe("Canceled");
  });

  it("counts down", () => {
    expect(countdown(ev({ start_at: start }), at("2026-12-15T23:35:00Z"))).toBe("in 25m");
    expect(countdown(ev({ start_at: start }), at("2026-12-15T21:55:00Z"))).toBe("in 2h 5m");
    expect(countdown(ev({ start_at: start }), at("2026-12-16T00:05:00Z"))).toBe("");
  });

  it("lays out a month", () => {
    // December 2026 starts on a Tuesday.
    const sun = monthGrid(2026, 11, 0);
    expect(sun[0]![0]).toBe("2026-11-29");
    expect(sun[0]![2]).toBe("2026-12-01");
    expect(sun.every((w) => w.length === 7)).toBe(true);
    expect(sun[sun.length - 1]![6]).toBe("2027-01-02");
    const mon = monthGrid(2026, 11, 1);
    expect(mon[0]![0]).toBe("2026-11-30");
    expect(monthGrid(2027, 1, 0).flat().includes("2027-02-28")).toBe(true);
  });
});

describe("Live Events grouping", () => {
  const now = new Date("2026-12-16T18:20:00Z");
  const end = { estimated_end: "2026-12-17T03:00:00Z" };
  const list = [
    ev({ ...end, id: 1, league_abbreviation: "NBA", start_at: "2026-12-16T18:00:00Z", status: "live" }),
    ev({ ...end, id: 2, league_abbreviation: "NHL", start_at: "2026-12-16T19:00:00Z" }),
    ev({ ...end, id: 3, league_abbreviation: "NBA", start_at: "2026-12-16T19:30:00Z", channels: [{ channel_id: 9 } as unknown as SportsEvent["channels"][number]] }),
    ev({ ...end, id: 4, league_abbreviation: "", league_name: "AHL", start_at: "2026-12-16T21:00:00Z", time_tbd: true }),
  ];
  it("counts leagues, most first", () => {
    expect(leagueCounts(list)).toEqual([
      { label: "NBA", count: 2 },
      { label: "AHL", count: 1 },
      { label: "NHL", count: 1 },
    ]);
  });
  it("groups by league with followed leagues first, keeping time order", () => {
    const g = groupByLeague(list, (e) => e.id === 2);
    expect(g.map((x) => x.label)).toEqual(["NHL", "NBA", "AHL"]);
    expect(g[1]!.events.map((e) => e.id)).toEqual([1, 3]);
  });
  it("knows watchable games", () => {
    expect(list.filter(isWatchable).map((e) => e.id)).toEqual([3]);
  });
  it("buckets starts by hour, live in the first, TBD left out", () => {
    const b = hourBuckets(list, now, 4);
    expect(b.map((x) => x.count)).toEqual([1, 2, 0, 0]);
    expect(b[1]!.firstId).toBe(2);
  });
});

describe("Live Events time slots", () => {
  const at = (h: number) => `2026-12-17T${String(h).padStart(2, "0")}:00:00Z`;
  const ch = (n: number) =>
    Array.from({ length: n }, (_, i) => ({ channel_id: i + 1, name: "C", number: null, logo_url: "", kind: "event", feed: "", programme: "" })) as SportsEvent["channels"];

  it("groups by start, leagues biggest first, games by follow, ways to watch, title", () => {
    const list = [
      ev({ id: 1, start_at: at(0), name: "Zeta", league_abbreviation: "NCAAM", source: "provider" }),
      ev({ id: 2, start_at: at(0), name: "Alpha", league_abbreviation: "NCAAM", source: "provider" }),
      ev({ id: 3, start_at: at(0), name: "Mid", league_abbreviation: "NCAAM", source: "provider", channels: ch(2) }),
      ev({ id: 4, start_at: at(0), name: "Pro", league_abbreviation: "NBA", source: "provider" }),
      ev({ id: 5, start_at: at(1), name: "Late", league_abbreviation: "NBA", source: "provider" }),
      ev({ id: 6, start_at: at(0), name: "Tbd", league_abbreviation: "NBA", source: "provider", time_tbd: true }),
    ];
    const s = timeSlots(list);
    expect(s.map((x) => [x.tbd, x.count])).toEqual([
      [false, 4],
      [false, 1],
      [true, 1],
    ]);
    expect(s[0]!.leagues.map((l) => l.label)).toEqual(["NCAAM", "NBA"]);
    expect(s[0]!.leagues[0]!.events.map((e) => e.id)).toEqual([3, 2, 1]);
    // A followed game lifts its league and itself to the top.
    expect(timeSlots(list, (e) => e.id === 4)[0]!.leagues.map((l) => l.label)).toEqual(["NBA", "NCAAM"]);
    expect(timeSlots(list, (e) => e.id === 1)[0]!.leagues[0]!.events.map((e) => e.id)).toEqual([1, 3, 2]);
  });

  it("crops the timeline to the busy hours with padding", () => {
    const b = [0, 0, 0, 2, 0, 5, 0, 0, 0].map((count) => ({ count }));
    expect(cropBuckets(b).map((x) => x.count)).toEqual([0, 2, 0, 5, 0]);
    expect(cropBuckets([{ count: 1 }, { count: 0 }]).length).toBe(2);
    expect(cropBuckets([{ count: 0 }])).toEqual([]);
  });
});

describe("Live now ranking", () => {
  const ch = (n: number) =>
    Array.from({ length: n }, (_, i) => ({ channel_id: i + 1, name: "C", number: null, logo_url: "", kind: "event", feed: "", programme: "" })) as SportsEvent["channels"];
  it("ranks follows, then ways to watch, then major leagues, then start", () => {
    const list = [
      ev({ id: 1, name: "Small", league_abbreviation: "NCAAM", source: "provider" }),
      ev({ id: 2, name: "Pro", league_abbreviation: "NBA", source: "provider" }),
      ev({ id: 3, name: "Busy", league_abbreviation: "NCAAM", source: "provider", channels: ch(3) }),
      ev({ id: 4, name: "Mine", league_abbreviation: "AHL", source: "provider" }),
      ev({ id: 5, name: "Early", league_abbreviation: "NCAAM", source: "provider", start_at: "2026-12-15T23:00:00Z" }),
    ];
    expect(byPopularity(list, (e) => e.id === 4).map((e) => e.id)).toEqual([4, 3, 2, 5, 1]);
  });
  it("puts games showing only the provider's waiting screen after games with a picture", () => {
    const waiting = ch(3).map((c) => ({ ...c, waiting: true }));
    const mixed = ch(2).map((c, i) => ({ ...c, waiting: i === 0 }));
    const slate = ev({ id: 1, name: "Slate", channels: waiting });
    const half = ev({ id: 2, name: "Half", channels: mixed });
    const guide = ev({ id: 3, name: "Guide", channels: ch(1).map((c) => ({ ...c, kind: "guide" as const, waiting: false })) });
    expect(isWaiting(slate)).toBe(true);
    expect(isWaiting(half)).toBe(false);
    expect(isWaiting(guide)).toBe(false);
    expect(isWaiting(ev({ id: 4 }))).toBe(false);
    expect(byPopularity([slate, half]).map((e) => e.id)).toEqual([2, 1]);
  });
});
