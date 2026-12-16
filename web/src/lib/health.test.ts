import { describe, expect, it } from "vitest";
import type { HealthSummary } from "../api/types";
import { healthDetail, healthLabel, healthTone, problemLabel } from "./health";

const base: HealthSummary = {
  score: 75,
  rated: false,
  attempts: 0,
  failures: 0,
  stalls: 0,
  drops: 0,
  reconnects: 0,
  play_hours: 0,
  avg_startup_seconds: null,
  last_problem: "",
  last_problem_at: null,
  last_played_at: null,
};

describe("health", () => {
  it("treats unrated streams as new", () => {
    expect(healthTone(base)).toBe("muted");
    expect(healthLabel(base)).toBe("new");
    expect(healthDetail(base)).toBe("Not played yet");
    expect(healthTone(null)).toBe("muted");
  });

  it("colours scores by band", () => {
    expect(healthTone({ ...base, rated: true, score: 92 })).toBe("ok");
    expect(healthTone({ ...base, rated: true, score: 70 })).toBe("warn");
    expect(healthTone({ ...base, rated: true, score: 30.4 })).toBe("bad");
    expect(healthLabel({ ...base, rated: true, score: 30.4 })).toBe("30");
  });

  it("summarises recent problems", () => {
    const h = { ...base, rated: true, attempts: 6, failures: 1.2, drops: 2.4, stalls: 0.3, play_hours: 3.24, avg_startup_seconds: 1.4 };
    expect(healthDetail(h)).toBe("1 failed start · 2 drops · 1.4 s to start · 3.2 h played");
    expect(healthDetail({ ...base, rated: true, attempts: 1, play_hours: 0.05 })).toBe("no problems");
  });

  it("names problems", () => {
    expect(problemLabel("stall")).toBe("Stalled");
    expect(problemLabel("")).toBe("");
  });
});
