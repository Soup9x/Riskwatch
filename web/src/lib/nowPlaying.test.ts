import { describe, expect, it } from "vitest";
import type { ActiveStream, ActiveViewer } from "../api/types";
import { idleReason, sortStreams, watcherNames, watchersOf } from "./nowPlaying";

const viewer = (id: number, username: string): ActiveViewer => ({
  id,
  user_id: id,
  username,
  client_ip: "192.0.2.1",
  user_agent: "",
  device: "Chrome on Windows",
  output: "browser",
  started_at: "2026-12-18T18:00:00Z",
  bytes_out: 0,
});

const relay = (p: Partial<ActiveStream>): ActiveStream => ({
  channel_id: 1,
  channel_name: "Ch",
  preset: "",
  stream_id: 1,
  stream_name: "s",
  provider_id: 1,
  provider_name: "P",
  started_at: "2026-12-18T18:00:00Z",
  bytes_in: 0,
  failovers: 0,
  lingering: false,
  checking: false,
  checks: [],
  feeds: [],
  viewers: [],
  ...p,
});

describe("watchersOf", () => {
  it("includes viewers of RedZone and transcode relays it feeds", () => {
    const game = relay({ channel_id: 5, feeds: [{ channel_id: 100, channel_name: "NFL RedZone", preset: "", redzone: true }] });
    const rz = relay({
      channel_id: 100,
      viewers: [viewer(1, "nolan")],
      feeds: [{ channel_id: 100, channel_name: "NFL RedZone", preset: "h264-720p", redzone: false }],
    });
    const tc = relay({ channel_id: 100, preset: "h264-720p", viewers: [viewer(2, "sam")] });
    const all = [game, rz, tc];
    const w = watchersOf(game, all);
    expect(w.map((x) => [x.viewer.username, x.through])).toEqual([
      ["nolan", "RedZone: NFL RedZone"],
      ["sam", "RedZone: NFL RedZone, converted (h264-720p)"],
    ]);
    expect(watcherNames(all)).toEqual(["nolan", "sam"]);
  });
});

describe("sortStreams", () => {
  it("puts watched relays first and background checks last", () => {
    const check = relay({ channel_id: -20, lingering: true, checking: true, checks: ["wrong-game check"] });
    const idle = relay({ channel_id: 2, lingering: true });
    const watched = relay({ channel_id: 3, viewers: [viewer(1, "nolan")] });
    expect(sortStreams([check, idle, watched]).map((s) => s.channel_id)).toEqual([3, 2, -20]);
    expect(idleReason(check)).toContain("wrong-game check");
  });
});
