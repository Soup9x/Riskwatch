import { describe, expect, it } from "vitest";
import { actionLabel, actionTone, formatSecret, outputLabel, sessionLength } from "./security";

describe("security helpers", () => {
  it("labels actions", () => {
    expect(actionLabel("login", true)).toBe("Signed in");
    expect(actionLabel("login_failed", false)).toBe("Failed sign-in");
    expect(actionLabel("two_factor_enabled", false)).toBe("Two-factor turned on (refused)");
    expect(actionLabel("brand_new", true)).toBe("brand new");
  });
  it("picks tones", () => {
    expect(actionTone("blocked", false)).toBe("bad");
    expect(actionTone("login_failed", false)).toBe("warn");
    expect(actionTone("new_device", true)).toBe("warn");
    expect(actionTone("login", true)).toBe("ok");
    expect(actionTone("logout", true)).toBe("muted");
  });
  it("describes sessions", () => {
    expect(sessionLength({ live: true, ended_at: null, seconds: 60 })).toEqual({ seconds: 60, label: "playing" });
    expect(sessionLength({ live: false, ended_at: null, seconds: 0 }).seconds).toBeNull();
    expect(sessionLength({ live: false, ended_at: "2026-12-17T00:00:00Z", seconds: 90 })).toEqual({ seconds: 90, label: "" });
    expect(outputLabel("xtream")).toBe("Xtream app");
  });
  it("groups secrets", () => {
    expect(formatSecret("ABCDEFGHIJ")).toBe("ABCD EFGH IJ");
  });
});
