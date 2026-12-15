import { describe, expect, it } from "vitest";
import { codecName, codecProblem, statusProblem, streamWatchURL, watchURL } from "./player";

describe("watchURL", () => {
  it("is absolute and same-origin", () => {
    expect(watchURL(7, "https://tv.test/watch/7")).toBe("https://tv.test/api/v1/channels/7/watch");
    expect(streamWatchURL(9, "https://tv.test/watch/stream/9")).toBe("https://tv.test/api/v1/streams/9/watch");
  });
});

describe("statusProblem", () => {
  it.each([
    [429, /as many streams/, true],
    [503, /connection limit/, true],
    [404, /no working streams/, false],
    [401, /Sign in/, false],
    [502, /could be opened/, true],
  ])("explains %i", (status, text, retry) => {
    const p = statusProblem(status);
    expect(p.message).toMatch(text);
    expect(p.retry).toBe(retry);
  });
});

describe("codecs", () => {
  it("names common codecs", () => {
    expect(codecName("avc1.64001f")).toBe("H.264");
    expect(codecName("hvc1.1.6.L93.B0")).toBe("H.265");
    expect(codecName("mp4a.40.2")).toBe("AAC");
    expect(codecName("ac-3")).toBe("AC-3");
    expect(codecName(undefined)).toBe("");
  });
  it("suggests an external player for unsupported formats", () => {
    const p = codecProblem(["MPEG-2", ""]);
    expect(p.message).toContain("(MPEG-2)");
    expect(p.external).toBe(true);
    expect(p.retry).toBe(false);
  });
});
