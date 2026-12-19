import { describe, expect, it } from "vitest";
import { ApiError } from "../api/queries";
import { airplayKey, castDeviceLabel, castError, castLoadRequest, castSupport, chromecastBlocked, isCasting, type CastSdk, type CastState } from "./cast";

describe("castSupport", () => {
  it.each([
    // Safari on a Mac or iPhone: AirPlay only.
    [{ airplayEvent: true, chrome: false, ios: false, secure: false }, { airplay: true, chromecast: "no" }],
    [{ airplayEvent: true, chrome: false, ios: true, secure: true }, { airplay: true, chromecast: "no" }],
    // Chrome on an iPhone is WebKit: no Cast SDK.
    [{ airplayEvent: true, chrome: true, ios: true, secure: true }, { airplay: true, chromecast: "no" }],
    // Chrome on a desktop or Android: Chromecast, but only over HTTPS.
    [{ airplayEvent: false, chrome: true, ios: false, secure: true }, { airplay: false, chromecast: "yes" }],
    [{ airplayEvent: false, chrome: true, ios: false, secure: false }, { airplay: false, chromecast: "insecure" }],
    // Firefox: neither.
    [{ airplayEvent: false, chrome: false, ios: false, secure: true }, { airplay: false, chromecast: "no" }],
  ])("%o", (env, want) => {
    expect(castSupport(env)).toEqual(want);
  });
});

describe("castError", () => {
  it("explains API and Cast SDK errors", () => {
    expect(castError(new ApiError("provider_limit", "x"))).toMatch(/no free connection/);
    expect(castError(new ApiError("user_limit", "x"))).toMatch(/as many streams/);
    expect(castError(new ApiError("bad_request", "kind must be channel"))).toBe("kind must be channel");
    expect(castError("cancel")).toBe(""); // the device menu was closed
    expect(castError("load_media_failed")).toMatch(/converted stream/);
    expect(castError("weird")).toBe("Casting failed (weird).");
    expect(castError(new Error("boom"))).toBe("boom");
  });
});

describe("isCasting", () => {
  const state: CastState = { device: "chromecast", target: { kind: "channel", id: 3 }, title: "A", preset: "", status: "playing" };
  it("matches the cast target", () => {
    expect(isCasting(state, { kind: "channel", id: 3 })).toBe(true);
    expect(isCasting(state, { kind: "stream", id: 3 })).toBe(false);
    expect(isCasting(null, { kind: "channel", id: 3 })).toBe(false);
  });
});

describe("castLoadRequest", () => {
  it("describes a live HLS stream with TS segments", () => {
    class MediaInfo {
      streamType?: string;
      hlsSegmentFormat?: string;
      hlsVideoSegmentFormat?: string;
      metadata?: unknown;
      constructor(
        public url: string,
        public contentType: string,
      ) {}
    }
    class LoadRequest {
      autoplay?: boolean;
      constructor(public media: MediaInfo) {}
    }
    const sdk = {
      media: {
        DEFAULT_MEDIA_RECEIVER_APP_ID: "CC1AD845",
        StreamType: { LIVE: "LIVE" },
        HlsSegmentFormat: { TS: "ts" },
        HlsVideoSegmentFormat: { TS: "mpeg2_ts" },
        MediaInfo,
        GenericMediaMetadata: class {
          title?: string;
          subtitle?: string;
        },
        LoadRequest,
      },
    } as unknown as CastSdk;
    const req = castLoadRequest(sdk, "http://192.168.1.20:9191/cast/abc/live.m3u8", "Lions at Bears") as unknown as LoadRequest;
    expect(req.autoplay).toBe(true);
    expect(req.media).toMatchObject({
      url: "http://192.168.1.20:9191/cast/abc/live.m3u8",
      contentType: "application/x-mpegurl",
      streamType: "LIVE",
      hlsSegmentFormat: "ts",
      hlsVideoSegmentFormat: "mpeg2_ts",
      metadata: { title: "Lions at Bears", subtitle: "Riskwatch" },
    });
  });
});

describe("chromecastBlocked", () => {
  it("explains why the Cast button can't cast", () => {
    const yes = castSupport({ airplayEvent: false, chrome: true, ios: false, secure: true });
    const brave = castSupport({ airplayEvent: false, chrome: true, ios: false, secure: true, brave: true });
    const http = castSupport({ airplayEvent: false, chrome: true, ios: false, secure: false, brave: true });
    expect(brave.brave).toBe(true);
    expect(chromecastBlocked(yes, "loading")).toBe("");
    expect(chromecastBlocked(yes, "ready")).toBe("");
    expect(chromecastBlocked(yes, "failed")).toMatch(/gstatic/);
    expect(chromecastBlocked(brave, "failed")).toMatch(/Shields/);
    expect(chromecastBlocked(http, "ready")).toMatch(/HTTPS/);
  });
});

describe("castDeviceLabel", () => {
  it("names where a cast plays", () => {
    expect(castDeviceLabel({ device: "tv", deviceName: "Living room" })).toBe("Living room");
    expect(castDeviceLabel({ device: "tv" })).toBe("the TV");
    expect(castDeviceLabel({ device: "airplay" })).toBe("AirPlay");
    expect(castDeviceLabel({ device: "chromecast" })).toBe("Chromecast");
    expect(airplayKey({ kind: "stream", id: 7 })).toBe("stream:7");
    expect(castError(new ApiError("no_device", "x"))).toMatch(/look for TVs again/);
  });
});
