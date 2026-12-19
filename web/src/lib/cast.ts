import { createContext, useContext } from "react";
import { ApiError } from "../api/queries";
import type { DockTarget } from "./dock";

/**
 * Casting sends one game to a TV on the local network. The TV fetches the
 * stream from the server itself (a short-lived HLS URL from POST /cast), so
 * it works without the browser's cookies:
 *
 * - AirPlay: Safari (iPhone, iPad, Mac) plays that URL in a native video
 *   element and hands it to an Apple TV or AirPlay TV.
 * - TVs (Chromecast, Google TV) the server knows: the server tells the TV
 *   to play the URL itself, so this works from any browser or phone.
 * - Chromecast from Chrome: Chrome (desktop, Android) loads it into
 *   Google's Default Media Receiver. Google's Cast SDK only works on secure
 *   pages (HTTPS or localhost).
 */

/** What this browser can cast to. chromecast is "insecure" when Chrome
 * could cast but the page isn't served over HTTPS. */
export type CastSupport = { airplay: boolean; chromecast: "yes" | "insecure" | "no"; brave?: boolean };

/** castSupport works out which casting this browser offers. */
export function castSupport(env: { airplayEvent: boolean; chrome: boolean; ios: boolean; secure: boolean; brave?: boolean }): CastSupport {
  const s: CastSupport = {
    airplay: env.airplayEvent,
    // Chrome on iPhone is WebKit underneath: no Cast SDK, but AirPlay works.
    // Other Chromium browsers (Brave, Edge, ...) may cast too: the button
    // shows and explains if Google's Cast library can't load.
    chromecast: !env.chrome || env.ios ? "no" : env.secure ? "yes" : "insecure",
  };
  if (env.brave) s.brave = true;
  return s;
}

/** The state of Google's Cast library: not asked for yet, loading, ready, or
 * failed (blocked, or the browser has no casting). */
export type SdkState = "idle" | "loading" | "ready" | "failed";

/** chromecastBlocked explains why the Cast button can't cast, or "" when it can try. */
export function chromecastBlocked(support: CastSupport, sdk: SdkState): string {
  if (support.chromecast === "insecure") {
    return "Chromecast needs Riskwatch opened over HTTPS (Google's rule for casting from web pages). AirPlay and the external player still work.";
  }
  if (support.chromecast === "yes" && sdk === "failed") {
    return support.brave
      ? "Brave didn't load Google's Cast library. Turn Shields off for this site (they can block www.gstatic.com), check brave://settings/extensions → Media Router is on, then restart Brave."
      : "This browser didn't load Google's Cast library, so it can't cast. Check that an ad blocker isn't blocking www.gstatic.com, or use Chrome.";
  }
  return "";
}

/** browserCastSupport reads castSupport from the running browser. */
export function browserCastSupport(): CastSupport {
  if (typeof window === "undefined") return { airplay: false, chromecast: "no" };
  const ua = navigator.userAgent;
  const ios = /iPhone|iPad|iPod/.test(ua) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  return castSupport({
    airplayEvent: "WebKitPlaybackTargetAvailabilityEvent" in window,
    // Any Chromium browser (Chrome, Brave, Edge, Opera): window.chrome is
    // missing in some of them, so the user agent decides.
    chrome: /Chrome\/|CriOS\/|Edg\//.test(ua) || "brave" in navigator,
    ios,
    secure: window.isSecureContext,
    brave: "brave" in navigator,
  });
}

/** castError explains why a cast could not start. */
export function castError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case "provider_limit":
        return "The provider has no free connection for this channel. Stop something that's playing and try again.";
      case "user_limit":
        return "Your account is already watching as many streams as it allows.";
      case "no_streams":
      case "not_found":
        return "This channel has no working streams right now.";
      case "transcode_unavailable":
        return "This server can't convert streams (no FFmpeg).";
      case "no_device":
        return "Riskwatch doesn't know that TV any more. Open the Cast menu and look for TVs again.";
    }
    return err.message;
  }
  if (typeof err === "string") {
    // Cast SDK error codes.
    switch (err) {
      case "cancel":
        return "";
      case "timeout":
        return "The TV didn't answer in time.";
      case "receiver_unavailable":
        return "No Chromecast was found on this network.";
      case "load_failed":
      case "load_media_failed":
        return "The TV couldn't play the stream. Its format may not be supported: try a converted stream.";
      case "session_error":
        return "The connection to the TV was lost.";
    }
    return `Casting failed (${err}).`;
  }
  return err instanceof Error ? err.message : "Casting failed.";
}

/** localWarning is shown when the cast URL names this computer. */
export const localWarning =
  "Riskwatch is open at localhost, which the TV can't reach. Open it by its network address (like http://192.168.1.20:9191), or set RISKWATCH_CAST_URL.";

// ---- Google Cast Web Sender SDK (loaded from Google on demand) ----

/** The parts of the Cast SDK this app uses. */
export type CastSdk = {
  framework: {
    CastContext: { getInstance(): CastContext };
    CastContextEventType: {
      CAST_STATE_CHANGED: string;
      SESSION_STATE_CHANGED: string;
    };
    SessionState: { SESSION_ENDED: string };
    CastState: {
      NO_DEVICES_AVAILABLE: string;
      NOT_CONNECTED: string;
      CONNECTING: string;
      CONNECTED: string;
    };
  };
  media: {
    DEFAULT_MEDIA_RECEIVER_APP_ID: string;
    StreamType: { LIVE: string };
    HlsSegmentFormat: { TS: string };
    HlsVideoSegmentFormat: { TS: string };
    MediaInfo: new (url: string, contentType: string) => CastMediaInfo;
    GenericMediaMetadata: new () => { title?: string; subtitle?: string };
    LoadRequest: new (m: CastMediaInfo) => { autoplay?: boolean };
  };
  AutoJoinPolicy: { ORIGIN_SCOPED: string };
};

type CastMediaInfo = {
  streamType?: string;
  hlsSegmentFormat?: string;
  hlsVideoSegmentFormat?: string;
  metadata?: unknown;
};

export type SdkSession = {
  getCastDevice(): { friendlyName: string };
  loadMedia(req: unknown): Promise<unknown>;
};

export type CastContext = {
  setOptions(o: { receiverApplicationId: string; autoJoinPolicy: string }): void;
  getCastState(): string;
  getCurrentSession(): SdkSession | null;
  requestSession(): Promise<unknown>;
  endCurrentSession(stopCasting: boolean): void;
  addEventListener(type: string, fn: (e: { castState?: string; sessionState?: string }) => void): void;
  removeEventListener(type: string, fn: (e: { castState?: string; sessionState?: string }) => void): void;
};

type CastWindow = Window & {
  __onGCastApiAvailable?: (ok: boolean) => void;
  cast?: { framework?: CastSdk["framework"] };
  chrome?: { cast?: Omit<CastSdk, "framework"> };
};

const SDK_URL = "https://www.gstatic.com/cv/js/sender/v1/cast_sender.js?loadCastFramework=1";
let sdk: Promise<CastSdk | null> | null = null;

/** loadCastSdk loads Google's Cast SDK once and sets it up for the Default
 * Media Receiver. It resolves null when casting isn't available. */
export function loadCastSdk(): Promise<CastSdk | null> {
  if (sdk) return sdk;
  sdk = new Promise((resolve) => {
    const w = window as CastWindow;
    const done = (ok: boolean) => {
      const framework = w.cast?.framework;
      const chromeCast = w.chrome?.cast;
      if (!ok || !framework || !chromeCast) return resolve(null);
      const s = { ...chromeCast, framework } as CastSdk;
      s.framework.CastContext.getInstance().setOptions({
        receiverApplicationId: s.media.DEFAULT_MEDIA_RECEIVER_APP_ID,
        autoJoinPolicy: s.AutoJoinPolicy.ORIGIN_SCOPED,
      });
      resolve(s);
    };
    w.__onGCastApiAvailable = done;
    // Some Chromium browsers load the script but never call back.
    setTimeout(() => resolve(null), 15_000);
    const el = document.createElement("script");
    el.src = SDK_URL;
    el.async = true;
    el.onerror = () => resolve(null);
    document.head.appendChild(el);
  });
  return sdk;
}

/** castLoadRequest describes a live HLS stream for the Default Media Receiver. */
export function castLoadRequest(s: CastSdk, url: string, title: string) {
  const media = new s.media.MediaInfo(url, "application/x-mpegurl");
  media.streamType = s.media.StreamType.LIVE;
  media.hlsSegmentFormat = s.media.HlsSegmentFormat.TS;
  media.hlsVideoSegmentFormat = s.media.HlsVideoSegmentFormat.TS;
  const meta = new s.media.GenericMediaMetadata();
  meta.title = title;
  meta.subtitle = "Riskwatch";
  media.metadata = meta;
  const req = new s.media.LoadRequest(media);
  req.autoplay = true;
  return req;
}

// ---- Shared cast state (CastProvider in components/Cast.tsx) ----

/** How a cast reaches the TV: Chrome's own cast menu, AirPlay, or a TV the
 * server casts to itself. */
export type CastDevice = "chromecast" | "airplay" | "tv";

/** A TV the server casts to. */
export type ServerTV = { id: string; name: string };

/** What is being cast. One game at a time: multiview can't be cast. */
export type CastState = {
  device: CastDevice;
  target: DockTarget;
  title: string;
  /** The server's cast id, once created. */
  id?: number;
  /** The HLS URL (AirPlay plays it in a native video element). */
  url?: string;
  /** The TV's name. */
  deviceName?: string;
  /** The TV the server casts to (device "tv"). */
  tv?: ServerTV;
  preset: string;
  status: "starting" | "playing" | "error";
  error?: string;
  /** A problem that doesn't stop the cast, such as a localhost URL. */
  warning?: string;
  /** One-tap AirPlay: a hidden video plays it to the TV (no Safari player shown). */
  hidden?: boolean;
  /** Safari wants a tap before the AirPlay stream plays. */
  needsTap?: boolean;
};

export type Cast = {
  support: CastSupport;
  /** A Chromecast was found on the network. */
  chromecastFound: boolean;
  /** Whether Google's Cast library loaded. */
  sdk: SdkState;
  state: CastState | null;
  /** A short message for the cast bar (e.g. why Chromecast is off). */
  notice: string;
  /** start casts target; held: the browser plays it now and hands it over.
   * tv names the TV for device "tv". AirPlay must be started straight from
   * a tap (Safari only opens its picker then). */
  start: (device: CastDevice, target: DockTarget, title: string, held: boolean, preset?: string, tv?: ServerTV) => void;
  /** prepareAirPlay gets a URL ready for target, so AirPlay's picker can
   * open on the very next tap. */
  prepareAirPlay: (target: DockTarget, held: boolean) => void;
  /** resumeAirPlay starts a one-tap AirPlay cast Safari held back. */
  resumeAirPlay: () => void;
  stop: () => void;
  /** loadSdk loads Google's Cast SDK (once) so Chromecasts can be found. */
  loadSdk: () => void;
  /** registerView marks a place that shows the cast (the player or the
   * pop-out page); while none is mounted, a cast bar shows instead. */
  registerView: () => () => void;
  showNotice: (msg: string) => void;
};

const noop = () => undefined;
export const CastCtx = createContext<Cast>({
  support: { airplay: false, chromecast: "no" },
  chromecastFound: false,
  sdk: "idle",
  state: null,
  notice: "",
  start: noop,
  prepareAirPlay: noop,
  resumeAirPlay: noop,
  stop: noop,
  loadSdk: noop,
  registerView: () => noop,
  showNotice: noop,
});

/** useCast reaches the cast state shared by the floating player and the pop-out page. */
export function useCast(): Cast {
  return useContext(CastCtx);
}

/** castDeviceLabel names where a cast plays. */
export function castDeviceLabel(state: Pick<CastState, "device" | "deviceName">): string {
  if (state.deviceName) return state.deviceName;
  return state.device === "airplay" ? "AirPlay" : state.device === "tv" ? "the TV" : "Chromecast";
}

/** airplayKey names a native player's data-rw-airplay attribute. */
export function airplayKey(t: Pick<DockTarget, "kind" | "id">): string {
  return `${t.kind}:${t.id}`;
}

/** isCasting reports whether t is the target being cast. */
export function isCasting(state: CastState | null, t: Pick<DockTarget, "kind" | "id">): boolean {
  return !!state && state.target.kind === t.kind && state.target.id === t.id;
}
