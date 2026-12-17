import { describe, expect, it } from "vitest";
import type { StreamQuality } from "../api/types";
import { qualityDetail, qualityLabel, qualityTone } from "./quality";

const hd: StreamQuality = {
  label: "1080p60",
  codec: "H.264",
  width: 1920,
  height: 1080,
  fps: 59.94,
  interlaced: false,
  bitrate_kbps: 6200,
  audio: ["AAC", "AC-3"],
  measured_at: "2026-12-17T20:00:00Z",
};

describe("quality", () => {
  it("labels and describes a picture", () => {
    expect(qualityLabel(hd)).toBe("1080p60");
    expect(qualityDetail(hd)).toBe("1920×1080 · 59.94 fps · H.264 · 6.2 Mbps · AAC, AC-3");
    expect(qualityTone(hd)).toBe("ok");
  });
  it("handles SD, interlaced and unknown", () => {
    const sd = { ...hd, label: "480i", width: 704, height: 480, fps: 29.97, interlaced: true, codec: "MPEG-2", bitrate_kbps: 800, audio: [] };
    expect(qualityDetail(sd)).toBe("704×480 · 29.97 fps interlaced · MPEG-2 · 800 kbps");
    expect(qualityTone(sd)).toBe("warn");
    expect(qualityLabel(null)).toBe("");
    expect(qualityDetail(undefined)).toBe("Picture not measured yet");
    expect(qualityTone(null)).toBe("muted");
  });
});
