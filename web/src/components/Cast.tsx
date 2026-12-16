import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createCast, stopCast, useTranscode } from "../api/queries";
import {
  browserCastSupport,
  castError,
  castLoadRequest,
  CastCtx,
  isCasting,
  loadCastSdk,
  localWarning,
  useCast,
  type Cast,
  type CastDevice,
  type CastSdk,
  type CastState,
  chromecastBlocked,
  type SdkState,
} from "../lib/cast";
import type { DockTarget } from "../lib/dock";
import { AirPlayIcon, CastIcon, CloseIcon } from "./icons";
import { Button, Select } from "./ui";

/**
 * CastProvider holds the one cast in progress (a game on a TV) for the
 * floating player and the pop-out page. A Chromecast cast keeps playing
 * when the player closes; a bar at the bottom then shows it with Stop.
 */
export function CastProvider({ children }: { children: ReactNode }) {
  const [support] = useState(browserCastSupport);
  const [state, setStateRaw] = useState<CastState | null>(null);
  const stateRef = useRef<CastState | null>(null);
  const setState = useCallback((s: CastState | null) => {
    stateRef.current = s;
    setStateRaw(s);
  }, []);
  const [sdk, setSdk] = useState<CastSdk | null>(null);
  const [sdkState, setSdkState] = useState<SdkState>("idle");
  const [found, setFound] = useState(false);
  const [views, setViews] = useState(0);
  const [notice, setNotice] = useState("");

  const loadSdk = useCallback(() => {
    if (support.chromecast !== "yes") return;
    setSdkState((s) => (s === "idle" ? "loading" : s));
    void loadCastSdk().then((s) => {
      setSdk(s);
      setSdkState(s ? "ready" : "failed");
    });
  }, [support.chromecast]);

  // Follow the Cast SDK: whether a Chromecast is around, and a session
  // ended from the TV or the browser's cast menu.
  useEffect(() => {
    if (!sdk) return;
    const fw = sdk.framework;
    const ctx = fw.CastContext.getInstance();
    const onState = () => setFound(ctx.getCastState() !== fw.CastState.NO_DEVICES_AVAILABLE);
    const onSession = (e: { sessionState?: string }) => {
      const cur = stateRef.current;
      if (e.sessionState === fw.SessionState.SESSION_ENDED && cur?.device === "chromecast") {
        if (cur.id) void stopCast(cur.id).catch(() => undefined);
        setState(null);
      }
    };
    onState();
    ctx.addEventListener(fw.CastContextEventType.CAST_STATE_CHANGED, onState);
    ctx.addEventListener(fw.CastContextEventType.SESSION_STATE_CHANGED, onSession);
    return () => {
      ctx.removeEventListener(fw.CastContextEventType.CAST_STATE_CHANGED, onState);
      ctx.removeEventListener(fw.CastContextEventType.SESSION_STATE_CHANGED, onSession);
    };
  }, [sdk, setState]);

  useEffect(() => {
    if (!notice) return;
    const t = setTimeout(() => setNotice(""), 8000);
    return () => clearTimeout(t);
  }, [notice]);

  const start = useCallback(
    (device: CastDevice, target: DockTarget, title: string, held: boolean, preset = "") => {
      const prev = stateRef.current;
      const base: CastState = {
        device,
        target,
        title,
        preset,
        status: "starting",
      };
      const fail = (err: unknown, id?: number) => {
        const msg = castError(err);
        if (id) void stopCast(id).catch(() => undefined);
        // A dismissed device menu changes nothing.
        if (!msg) {
          if (stateRef.current === base) setState(prev);
          return;
        }
        setState({ ...base, status: "error", error: msg });
      };
      const replacePrev = () => {
        // The same TV now plays something else: end the old cast's URL.
        if (prev?.id) void stopCast(prev.id).catch(() => undefined);
      };

      if (device === "airplay") {
        setState(base);
        createCast({ kind: target.kind, id: target.id, held, preset }).then((c) => {
          replacePrev();
          setState({
            ...base,
            id: c.id,
            url: c.url,
            status: "playing",
            warning: c.local ? localWarning : undefined,
          });
        }, fail);
        return;
      }

      void (async () => {
        const s = await loadCastSdk();
        // Nothing has changed yet: a problem here is a short notice, and the
        // player keeps playing.
        if (!s) {
          setSdkState("failed");
          return setNotice(chromecastBlocked(support, "failed"));
        }
        const ctx = s.framework.CastContext.getInstance();
        if (!ctx.getCurrentSession()) {
          // Called straight from the click, so Chrome shows its device menu.
          try {
            await ctx.requestSession();
          } catch (err) {
            const msg = castError(err);
            if (msg) setNotice(msg);
            return;
          }
        }
        setState(base);
        let id: number | undefined;
        try {
          const c = await createCast({
            kind: target.kind,
            id: target.id,
            held,
            preset,
          });
          id = c.id;
          const session = ctx.getCurrentSession();
          if (!session) throw "session_error";
          await session.loadMedia(castLoadRequest(s, c.url, title));
          replacePrev();
          setState({
            ...base,
            id,
            url: c.url,
            status: "playing",
            deviceName: session.getCastDevice().friendlyName,
            warning: c.local ? localWarning : undefined,
          });
        } catch (err) {
          fail(err, id);
        }
      })();
    },
    [setState, support],
  );

  const stop = useCallback(() => {
    const cur = stateRef.current;
    setState(null);
    if (!cur) return;
    if (cur.id) void stopCast(cur.id).catch(() => undefined);
    if (cur.device === "chromecast") {
      void loadCastSdk().then((s) => s?.framework.CastContext.getInstance().endCurrentSession(true));
    }
  }, [setState]);

  const registerView = useCallback(() => {
    setViews((n) => n + 1);
    return () => setViews((n) => n - 1);
  }, []);

  const value = useMemo<Cast>(
    () => ({
      support,
      chromecastFound: found,
      sdk: sdkState,
      state,
      notice,
      start,
      stop,
      loadSdk,
      registerView,
      showNotice: setNotice,
    }),
    [support, found, sdkState, state, notice, start, stop, loadSdk, registerView],
  );

  return (
    <CastCtx value={value}>
      {children}
      {((state && state.device === "chromecast" && views === 0) || notice) && <CastBar />}
    </CastCtx>
  );
}

/** CastBar shows a Chromecast cast while no player shows it, and short notices. */
function CastBar() {
  const { state, notice, stop } = useCast();
  return (
    <div className="rw-pop fixed bottom-4 left-4 z-50 flex max-w-[92vw] items-center gap-2 rounded-full border border-[#2a2a30] bg-[#141417] py-1.5 pr-1.5 pl-3 text-sm shadow-2xl shadow-black/80 ring-1 ring-accent/25">
      <CastIcon size={16} />
      {state && state.device === "chromecast" ? (
        <>
          <span className="min-w-0 truncate">
            {state.status === "error" ? (
              state.error
            ) : (
              <>
                Casting <span className="font-semibold text-strong">{state.title}</span>
                {state.deviceName && <> to {state.deviceName}</>}
              </>
            )}
          </span>
          <button
            type="button"
            onClick={stop}
            className="inline-flex shrink-0 items-center gap-1 rounded-full bg-accent px-2.5 py-1 text-xs font-semibold text-white hover:bg-accent-hover"
          >
            <CloseIcon size={12} /> Stop casting
          </button>
        </>
      ) : (
        <span className="pr-2">{notice}</span>
      )}
    </div>
  );
}

/** CastButtons are the AirPlay and Chromecast buttons for what a player
 * plays, shown only where the browser can cast. While it is cast, the
 * button is lit and stops the cast. */
export function CastButtons({ target, title, held = true, className }: { target: DockTarget; title: string; held?: boolean; className: string }) {
  const { support, chromecastFound, sdk, state, start, stop, loadSdk, showNotice } = useCast();
  useEffect(loadSdk, [loadSdk]);
  const casting = isCasting(state, target) ? state?.device : undefined;
  const blocked = chromecastBlocked(support, sdk);
  const lit = "!bg-accent !text-white";
  return (
    <>
      {support.airplay && (
        <button
          type="button"
          className={`${className} ${casting === "airplay" ? lit : ""}`}
          onClick={() => (casting === "airplay" ? stop() : start("airplay", target, title, held))}
          title={casting === "airplay" ? "Stop AirPlay" : "AirPlay to a TV"}
          aria-label={casting === "airplay" ? "Stop AirPlay" : "AirPlay"}
          aria-pressed={casting === "airplay"}
        >
          <AirPlayIcon />
        </button>
      )}
      {support.chromecast !== "no" && (
        <button
          type="button"
          className={`${className} ${casting === "chromecast" ? lit : ""} ${blocked ? "opacity-50" : ""}`}
          onClick={() => {
            if (casting === "chromecast") stop();
            else if (blocked) showNotice(blocked);
            else start("chromecast", target, title, held);
          }}
          title={
            casting === "chromecast"
              ? "Stop casting"
              : blocked
                ? "Chromecast isn't available here: click for why"
                : chromecastFound
                  ? "Cast to a TV"
                  : "Cast to a TV (no Chromecast found yet)"
          }
          aria-label={casting === "chromecast" ? "Stop casting" : "Cast"}
          aria-pressed={casting === "chromecast"}
        >
          <CastIcon />
        </button>
      )}
    </>
  );
}

/** CastView shows what a player plays, or, while that is being cast, the
 * cast instead: a panel for Chromecast (the browser stops playing, the TV
 * plays), or the AirPlay player (Safari plays the cast URL and hands it to
 * the TV). */
export function CastView({ target, compact = false, children }: { target: DockTarget; compact?: boolean; children: ReactNode }) {
  const { state, registerView } = useCast();
  const mine = isCasting(state, target);
  useEffect(() => (mine ? registerView() : undefined), [mine, registerView]);
  if (!state || !mine) return <>{children}</>;
  if (state.device === "airplay" && state.url) return <AirPlayPlayer state={state} url={state.url} compact={compact} />;
  return <CastPanel state={state} compact={compact} />;
}

function CastPanel({ state, compact }: { state: CastState; compact: boolean }) {
  const { start, stop } = useCast();
  const transcode = useTranscode();
  const presets = transcode.data?.presets.filter((p) => p.available) ?? [];
  const device = state.device === "airplay" ? "AirPlay" : (state.deviceName ?? "Chromecast");
  return (
    <div className="flex aspect-video flex-col items-center justify-center gap-3 rounded-md bg-black p-4 text-center text-sm">
      <span className="text-accent-fg">
        {state.device === "airplay" ? <AirPlayIcon size={compact ? 24 : 40} /> : <CastIcon size={compact ? 24 : 40} />}
      </span>
      {state.status === "error" ? (
        <p className="max-w-md text-accent-fg">{state.error}</p>
      ) : state.status === "starting" ? (
        <p className="text-muted">Starting on {device}… the TV needs a few seconds to begin.</p>
      ) : (
        <p>
          Playing on <span className="font-semibold text-strong">{device}</span>
        </p>
      )}
      {state.warning && <p className="max-w-md rounded-lg border border-warn/40 bg-warn/10 px-3 py-2 text-xs">{state.warning}</p>}
      <div className="flex flex-wrap items-center justify-center gap-2">
        {state.status === "error" && <Button onClick={() => start(state.device, state.target, state.title, true, state.preset)}>Try again</Button>}
        <Button variant="primary" onClick={stop}>
          {state.status === "error" ? "Back to this screen" : "Stop casting"}
        </Button>
      </div>
      {!compact && presets.length > 0 && state.status !== "starting" && (
        <label
          className="flex items-center gap-2 text-xs text-muted"
          title="If the TV shows nothing or has no sound, a converted stream usually plays"
        >
          Stream
          <Select
            className="!py-0.5 text-xs"
            value={state.preset}
            onChange={(e) => start(state.device, state.target, state.title, true, e.target.value)}
          >
            <option value="">Original</option>
            {presets.map((p) => (
              <option key={p.name} value={p.name}>
                {p.label}
              </option>
            ))}
          </Select>
        </label>
      )}
    </div>
  );
}

type AirPlayVideo = HTMLVideoElement & {
  webkitShowPlaybackTargetPicker?: () => void;
  webkitCurrentPlaybackTargetIsWireless?: boolean;
};

/** AirPlayPlayer plays the cast URL with Safari's own HLS player, which can
 * hand it to an Apple TV. The picker needs a tap of its own. */
function AirPlayPlayer({ state, url, compact }: { state: CastState; url: string; compact: boolean }) {
  const { stop } = useCast();
  const ref = useRef<AirPlayVideo>(null);
  const [wireless, setWireless] = useState(false);
  const [devices, setDevices] = useState(true);
  useEffect(() => {
    const v = ref.current;
    if (!v) return;
    const onWireless = () => setWireless(!!v.webkitCurrentPlaybackTargetIsWireless);
    const onAvail = (e: Event) => setDevices((e as Event & { availability?: string }).availability === "available");
    v.addEventListener("webkitcurrentplaybacktargetiswirelesschanged", onWireless);
    v.addEventListener("webkitplaybacktargetavailabilitychanged", onAvail);
    return () => {
      v.removeEventListener("webkitcurrentplaybacktargetiswirelesschanged", onWireless);
      v.removeEventListener("webkitplaybacktargetavailabilitychanged", onAvail);
    };
  }, []);
  const pick = () => {
    const v = ref.current;
    if (!v) return;
    void v.play().catch(() => undefined);
    v.webkitShowPlaybackTargetPicker?.();
  };
  return (
    <div className="flex flex-col gap-2">
      <video ref={ref} src={url} controls autoPlay playsInline x-webkit-airplay="allow" className="aspect-video w-full rounded-md bg-black" />
      <div className={`flex flex-wrap items-center gap-2 text-xs ${compact ? "px-1" : ""}`}>
        <AirPlayIcon size={14} />
        <span className="min-w-0 flex-1 text-muted">
          {wireless
            ? "Playing on your TV. Keep this player open while you watch."
            : devices
              ? "Choose your Apple TV or AirPlay TV. The stream takes a few seconds to start."
              : "No AirPlay device found on this network."}
        </span>
        {state.warning && <span className="w-full rounded border border-warn/40 bg-warn/10 px-2 py-1">{state.warning}</span>}
        <Button variant="primary" onClick={pick}>
          {wireless ? "Change device" : "Choose AirPlay device"}
        </Button>
        <Button onClick={stop}>Back to this screen</Button>
      </div>
    </div>
  );
}
