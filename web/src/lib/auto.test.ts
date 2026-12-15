import { describe, expect, it } from "vitest";
import type { ChannelAuto } from "../api/types";
import { autoState, confidenceTone, lockedLabel } from "./auto";

const base: ChannelAuto = {
  kind: "event",
  locked: [],
  event_id: 1,
  feed: "",
  starts_at: "2026-12-06T13:00:00Z",
  active_from: "2026-12-06T10:00:00Z",
  active_until: "2026-12-06T16:30:00Z",
  active: false,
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
