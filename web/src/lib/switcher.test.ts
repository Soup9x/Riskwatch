import { describe, expect, it } from "vitest";
import type { SportsEvent, WatchChannel } from "../api/types";
import { eventFor, feedOptions, stepLive, watchTargetOf } from "./sports";

function ev(id: number, over: Partial<SportsEvent> = {}): SportsEvent {
  return {
    id,
    league_id: 1,
    league_name: "L",
    league_abbreviation: "L",
    sport: "",
    source: "espn",
    kind: "team",
    name: `Game ${id}`,
    short_name: "",
    start_at: "2026-12-16T00:00:00Z",
    end_at: null,
    time_tbd: false,
    status: "live",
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

function chan(id: number, over: Partial<WatchChannel> = {}): WatchChannel {
  return {
    channel_id: id,
    name: `Ch ${id}`,
    number: null,
    logo_url: "",
    kind: "event",
    feed: "",
    programme: "",
    active_from: null,
    active_until: null,
    waiting: false,
    ...over,
  };
}

const feed = (id: number, feed: string, alternate = false) => ({
  stream_id: id,
  name: `raw ${id}`,
  provider_id: 1,
  provider_name: "P",
  feed,
  alternate,
});

describe("channel switcher", () => {
  const game = ev(1, {
    channels: [chan(12, { kind: "guide", programme: "Game 1 live" }), chan(11, { feed: "Away" }), chan(10)],
    streams: [feed(21, "Driver cam", true), feed(20, "Home Stream"), feed(22, "")],
  });

  it("lists channels (main first) and then every feed (alternates last)", () => {
    const opts = feedOptions(game);
    expect(opts.map((o) => `${o.target.kind[0]}${o.target.id}:${o.label}`)).toEqual([
      "c10:Main",
      "c11:Away",
      "c12:Ch 12",
      "s20:Home Stream",
      "s22:Provider feed",
      "s21:Driver cam",
    ]);
    expect(opts[5]?.alternate).toBe(true);
  });

  it("finds the event a channel or feed carries, live first", () => {
    const ended = ev(2, { status: "final", channels: [chan(10)] });
    const now = new Date("2026-12-16T01:00:00Z");
    expect(eventFor([ended, game], { kind: "channel", id: 10 }, now)?.id).toBe(1);
    expect(eventFor([ended, game], { kind: "stream", id: 21 }, now)?.id).toBe(1);
    expect(eventFor([ended, game], { kind: "channel", id: 99 }, now)).toBeUndefined();
    expect(eventFor([game], null, now)).toBeUndefined();
  });

  it("plays an event's main channel, else its first main feed", () => {
    expect(watchTargetOf(game)).toMatchObject({ kind: "channel", id: 10 });
    expect(watchTargetOf(ev(3, { streams: [feed(31, "Cam", true), feed(30, "Main")] }))).toMatchObject({ kind: "stream", id: 30 });
    expect(watchTargetOf(ev(4))).toBeUndefined();
  });

  it("steps through live games, wrapping", () => {
    const live = [ev(1, { channels: [chan(1)] }), ev(2, { channels: [chan(2)] }), ev(3, { streams: [feed(3, "")] })];
    expect(stepLive(live, { kind: "channel", id: 1 }, 1)?.id).toBe(2);
    expect(stepLive(live, { kind: "channel", id: 1 }, -1)?.id).toBe(3);
    expect(stepLive(live, { kind: "stream", id: 3 }, 1)?.id).toBe(1);
    expect(stepLive(live, { kind: "channel", id: 9 }, 1)?.id).toBe(1);
    expect(stepLive(live.slice(0, 1), { kind: "channel", id: 1 }, 1)).toBeUndefined();
    expect(stepLive([], null, 1)).toBeUndefined();
  });
});
