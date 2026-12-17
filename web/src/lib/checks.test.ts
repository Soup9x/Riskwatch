import { describe, expect, it } from "vitest";
import type { StreamCheck } from "../api/types";
import { checkApplies, checkDetail, checkLabel, checkTone } from "./checks";

const now = new Date("2026-12-17T02:00:00Z");
const base: StreamCheck = {
  stream_id: 2,
  stream_name: "NBA 02: Comets @ Hawks",
  provider_name: "Prov",
  channel_id: 1,
  channel_name: "NBA: Comets @ Hawks",
  event_id: 10,
  event_title: "Lakeside Comets at Riverton Hawks",
  checked_at: "2026-12-17T01:56:00Z",
  verdict: "wrong",
  reason: "",
  detected_event_id: 11,
  detected_title: "Dunmore Heat at Port Ellis Bears",
  expected_score: 0,
  detected_score: 14,
  heard: ["Bears ×4", "Whitcombe ×2"],
  seconds: 40,
  shared: false,
  ignored: false,
  current: true,
};

describe("checks", () => {
  it("describes a wrong game", () => {
    expect(checkTone(base)).toBe("bad");
    expect(checkLabel(base)).toBe("wrong game");
    expect(checkDetail(base, now)).toBe("Playing Dunmore Heat at Port Ellis Bears, from captions, 4m ago · heard Bears ×4, Whitcombe ×2");
  });
  it("mutes dismissed, old and unknown checks", () => {
    expect(checkApplies({ ...base, ignored: true })).toBe(false);
    expect(checkTone({ ...base, ignored: true })).toBe("muted");
    expect(checkLabel({ ...base, current: false })).toBe("checked earlier");
    const unknown = { ...base, verdict: "unknown" as const, reason: "no_captions", heard: [] };
    expect(checkTone(unknown)).toBe("muted");
    expect(checkLabel(unknown)).toBe("no captions");
    expect(checkDetail(unknown, now)).toBe("Couldn't tell (no captions), 4m ago · own connection");
  });
  it("marks a match ok", () => {
    const m = { ...base, verdict: "match" as const, detected_event_id: null, detected_title: "", heard: ["Hawks ×3"] };
    expect(checkTone(m)).toBe("ok");
    expect(checkDetail(m, now)).toBe("Captions name Lakeside Comets at Riverton Hawks, 4m ago · heard Hawks ×3");
  });
});
