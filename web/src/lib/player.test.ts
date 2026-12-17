import { describe, expect, it } from "vitest";
import { codecName, codecProblem, fallbackPreset, statusProblem, streamWatchURL, watchURL, prefersNativeHls, sameOriginPath } from "./player";

describe("watchURL", () => {
  it("is absolute and same-origin", () => {
    expect(watchURL(7, "https://tv.test/watch/7")).toBe("https://tv.test/api/v1/channels/7/watch");
    expect(streamWatchURL(9, "https://tv.test/watch/stream/9")).toBe("https://tv.test/api/v1/streams/9/watch");
    expect(streamWatchURL(9, "https://tv.test/", "browser")).toBe("https://tv.test/api/v1/streams/9/watch?preset=browser");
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

describe("fallbackPreset", () => {
  const all = new Set(["remux", "audio-aac", "browser"]);
  it.each([
    [{ video: "H.264", audio: "AC-3" }, all, "", "audio-aac"],
    [{ video: "", audio: "AC-3" }, all, "", "browser"],
    [{ video: "H.265", audio: "AAC" }, all, "", "browser"],
    [{ video: "", audio: "" }, all, "", "browser"],
    [{ video: "H.264", audio: "AC-3" }, new Set(["browser"]), "", "browser"],
    [{ video: "", audio: "AC-3" }, new Set(["audio-aac"]), "", "audio-aac"],
    [{ video: "", audio: "AAC" }, new Set(["audio-aac"]), "", ""],
    [{ video: "", audio: "AC-3" }, all, "browser", ""],
    [{ video: "", audio: "" }, new Set<string>(), "", ""],
  ])("%o with %o (current %s) -> %s", (codecs, available, current, want) => {
    expect(fallbackPreset(codecs, available, current)).toBe(want);
  });
  it("adds the preset to the watch URL", () => {
    expect(watchURL(7, "https://tv.test/", "browser")).toBe("https://tv.test/api/v1/channels/7/watch?preset=browser");
  });
});

describe("native HLS on iPhone and iPad", () => {
  it("uses Safari's player for a single tile only", () => {
    expect(prefersNativeHls({ ios: true, canPlayHls: true }, false)).toBe(true);
    expect(prefersNativeHls({ ios: true, canPlayHls: true }, true)).toBe(false);
    expect(prefersNativeHls({ ios: false, canPlayHls: true }, false)).toBe(false);
    expect(prefersNativeHls({ ios: true, canPlayHls: false }, false)).toBe(false);
  });
  it("plays cast URLs from the page's own address", () => {
    expect(sameOriginPath("http://192.168.1.20:9191/cast/abc/live.m3u8")).toBe("/cast/abc/live.m3u8");
  });
});
