import { describe, expect, it } from "vitest";
import { active, appendLog, checkState, maxLogChars, updateStep } from "./updates";

describe("updateStep", () => {
  it.each([
    [undefined, -1],
    ["Starting", -1],
    ["Waiting for the host updater", -1],
    ["Fetching main", 0],
    ["Updating abc1234 -> def5678 (main)", 0],
    ["Installing the host updater (updates from the web UI)", 0],
    ["Building image (first build takes a few minutes)", 1],
    ["Backing up the database", 2],
    ["Backed up the database to /data/backups/x.db", 2],
    ["Starting Riskwatch", 3],
    ["Waiting for Riskwatch to become healthy", 4],
    ["Rolling back to abc1234: the new version did not become healthy", 4],
  ])("%s -> %i", (phase, want) => {
    expect(updateStep(phase)).toBe(want);
  });
});

describe("active", () => {
  it("is true only while queued or running", () => {
    expect(active("queued")).toBe(true);
    expect(active("running")).toBe(true);
    expect(active("succeeded")).toBe(false);
    expect(active(undefined)).toBe(false);
  });
});

describe("appendLog", () => {
  it("appends, resets and keeps whole lines when trimming", () => {
    expect(appendLog("a\n", { text: "b\n", reset: false })).toBe("a\nb\n");
    expect(appendLog("a\n", { text: "new\n", reset: true })).toBe("new\n");
    const long = "x".repeat(maxLogChars) + "\n";
    const out = appendLog(long, { text: "tail\n", reset: false });
    expect(out).toBe("tail\n");
  });
});

describe("checkState", () => {
  it("prefers update available, then errors", () => {
    expect(checkState({ update_available: true, remote: { error: "x", checked_at: "" } })).toBe("available");
    expect(checkState({ update_available: false })).toBe("unchecked");
    expect(checkState({ update_available: false, remote: { error: "rate", checked_at: "" } })).toBe("error");
    expect(checkState({ update_available: false, remote: { checked_at: "" } })).toBe("current");
  });
});
