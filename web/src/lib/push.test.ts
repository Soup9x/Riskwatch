import { describe, expect, it } from "vitest";
import { deviceName, isIOS, keyBytes, pushState, sameKey, type PushEnv } from "./push";

const env = (o: Partial<PushEnv>): PushEnv => ({ apis: true, secure: true, ios: false, standalone: false, permission: "default", ...o });

describe("pushState", () => {
  it.each([
    [env({}), "ready"],
    [env({ secure: false }), "insecure"],
    [env({ ios: true }), "install"],
    [env({ ios: true, standalone: true }), "ready"],
    [env({ ios: true, standalone: true, apis: false }), "unsupported"],
    [env({ permission: "denied" }), "denied"],
    [env({ apis: false }), "unsupported"],
  ] as const)("%o -> %s", (e, want) => {
    expect(pushState(e)).toBe(want);
  });
});

describe("device detection", () => {
  const iphone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Mobile/15E148 Safari/604.1";
  const ipadAsMac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Safari/605.1.15";
  const chromeWin = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";
  it("names devices", () => {
    expect(deviceName(iphone)).toBe("iPhone");
    expect(deviceName(ipadAsMac, "MacIntel", 5)).toBe("iPad");
    expect(deviceName(ipadAsMac, "MacIntel", 0)).toBe("Safari on Mac");
    expect(deviceName(chromeWin)).toBe("Chrome on Windows");
  });
  it("finds iOS, including iPads that claim to be Macs", () => {
    expect(isIOS(iphone, "iPhone", 5)).toBe(true);
    expect(isIOS(ipadAsMac, "MacIntel", 5)).toBe(true);
    expect(isIOS(ipadAsMac, "MacIntel", 0)).toBe(false);
  });
});

describe("keys", () => {
  it("decodes base64url keys", () => {
    const k = keyBytes("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4");
    expect(k.length).toBe(65);
    expect(k[0]).toBe(4);
    expect(sameKey(k.buffer, k)).toBe(true);
    expect(sameKey(new Uint8Array(65).buffer, k)).toBe(false);
    expect(sameKey(null, k)).toBe(false);
  });
});
