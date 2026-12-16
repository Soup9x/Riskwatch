import { describe, expect, it } from "vitest";
import type { AutoIssue, Channel, ChannelAuto } from "../api/types";
import { autoState, channelState, confidenceTone, groupChannels, groupIssues, lockedLabel } from "./auto";

const base: ChannelAuto = {
  kind: "event",
  locked: [],
  event_id: 1,
  feed: "",
  starts_at: "2026-12-06T13:00:00Z",
  active_from: "2026-12-06T10:00:00Z",
  active_until: "2026-12-06T16:30:00Z",
  active: false,
  league: "NFL",
};

describe("autoState", () => {
  it("labels regular and event channels", () => {
    expect(autoState(null)).toBeNull();
    expect(autoState({ ...base, kind: "regular", active: true })?.label).toBe("Auto");
    expect(autoState({ ...base, active: true })?.label).toBe("Event · on air");
    expect(autoState(base, new Date("2026-12-06T09:00:00Z"))?.label).toBe("Event · upcoming");
    expect(autoState(base, new Date("2026-12-06T18:00:00Z"))?.label).toBe("Event · ended");
  });
});

describe("helpers", () => {
  it("colours confidence and lists locks", () => {
    expect(confidenceTone(0.95)).toBe("ok");
    expect(confidenceTone(0.8)).toBe("warn");
    expect(confidenceTone(0.4)).toBe("bad");
    expect(lockedLabel([])).toBe("");
    expect(lockedLabel(["name", "tvg_id"])).toBe("You set: name, tvg-id");
  });
});

describe("groupIssues", () => {
  const is = (id: number, league: string, kind: AutoIssue["kind"] = "unmatched_event"): AutoIssue => ({
    id,
    kind,
    league,
    message: "",
    stream_id: id,
    stream_name: `s${id}`,
    stream_group: "",
    provider_name: "",
    channel_id: null,
    channel_name: "",
    dismissed: false,
    first_seen_at: "2026-12-16T00:00:00Z",
    last_seen_at: "2026-12-16T00:00:00Z",
    alerted_at: null,
    candidates: [],
  });
  it("groups by league, biggest first, unknown last", () => {
    const g = groupIssues([is(1, ""), is(2, "NHL"), is(3, "NFL"), is(4, "NFL", "low_confidence"), is(5, "NHL")]);
    expect(g.map((x) => x.label)).toEqual(["NFL", "NHL", "Other"]);
    expect(g[0]?.kinds).toEqual({ unmatched_event: 1, low_confidence: 1 });
    expect(g[0]?.issues.map((x) => x.id)).toEqual([3, 4]);
  });
});

describe("channel states and sections", () => {
  const now = new Date("2026-12-06T12:00:00Z");
  const ch = (id: number, name: string, auto: Partial<ChannelAuto> | null, group = ""): Channel =>
    ({ id, name, group_name: group, auto: auto ? { ...base, ...auto } : null }) as Channel;
  it("knows live, upcoming, ended and regular", () => {
    expect(channelState(ch(1, "a", null), now)).toBe("regular");
    expect(channelState(ch(1, "a", { kind: "regular" }), now)).toBe("regular");
    // 12:00 is inside the window's lead time, before the 13:00 start.
    expect(channelState(ch(1, "a", {}), now)).toBe("upcoming");
    expect(channelState(ch(1, "a", {}), new Date("2026-12-06T13:30:00Z"))).toBe("live");
    expect(channelState(ch(1, "a", { starts_at: null }), now)).toBe("live");
    expect(channelState(ch(1, "a", {}), new Date("2026-12-06T09:00:00Z"))).toBe("upcoming");
    expect(channelState(ch(1, "a", {}), new Date("2026-12-06T17:00:00Z"))).toBe("ended");
  });
  it("puts live leagues first, then regular channels by group", () => {
    const later = { active_from: "2026-12-07T10:00:00Z", active_until: "2026-12-07T16:00:00Z", starts_at: "2026-12-07T13:00:00Z" };
    const s = groupChannels(
      [
        ch(1, "News", null, "News"),
        ch(2, "NHL: A @ B", { league: "NHL", ...later }),
        ch(3, "NFL: C @ D", { league: "NFL", starts_at: "2026-12-06T11:30:00Z" }),
        ch(4, "Sports TV", { kind: "regular", league: "" }, "Sports"),
        ch(5, "NHL: E @ F", { league: "NHL", ...later, starts_at: "2026-12-07T12:00:00Z" }),
      ],
      now,
    );
    expect(s.map((x) => x.label)).toEqual(["NFL", "NHL", "News", "Sports"]);
    expect(s[0]?.live).toBe(1);
    expect(s[1]?.channels.map((c) => c.id)).toEqual([5, 2]);
  });
});
