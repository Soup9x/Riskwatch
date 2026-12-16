import { describe, expect, it } from "vitest";
import type { GameReminders } from "../api/types";
import { reminderSummary } from "./reminders";

const base: GameReminders = {
  enabled: true,
  lead_minutes: 15,
  teams: true,
  leagues: true,
  quiet_start: "",
  quiet_end: "",
  time_zone: "",
  destinations: [],
  link_base: "",
};

describe("reminderSummary", () => {
  it("describes the settings", () => {
    expect(reminderSummary({ ...base, enabled: false })).toBe("Off");
    expect(reminderSummary(base)).toBe(
      "15 min before games of your teams and leagues",
    );
    expect(
      reminderSummary({
        ...base,
        leagues: false,
        lead_minutes: 30,
        quiet_start: "23:00",
        quiet_end: "07:00",
      }),
    ).toBe("30 min before games of your teams, quiet 23:00–07:00");
    expect(reminderSummary({ ...base, teams: false, leagues: false })).toMatch(
      /neither/,
    );
  });
});
