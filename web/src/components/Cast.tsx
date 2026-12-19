import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { createCast, getCast, stopCast, useAddCastTV, useCastTVs, useRemoveCastTV, useScanCastTVs, useTranscode } from "../api/queries";
import {
  airplayKey,
  browserCastSupport,
  castDeviceLabel,
  castError,
  castLoadRequest,
  CastCtx,
  chromecastBlocked,
  isCasting,
  loadCastSdk,
  localWarning,
  useCast,
  type Cast,
  type CastDevice,
  type CastSdk,
  type CastState,
  type SdkState,
  type ServerTV,
} from "../lib/cast";
import type { DockTarget } from "../lib/dock";
import { useUser } from "../lib/user";
import { AirPlayIcon, CastIcon, CloseIcon, MonitorIcon, TvIcon } from "./icons";
import { Button, Input, Select } from "./ui";

type AirPlayVideo = HTMLVideoElement & {
  webkitShowPlaybackTargetPicker?: () => void;
  webkitCurrentPlaybackTargetIsWireless?: boolean;
};

/** An AirPlay URL made ahead of a tap, so Safari's picker opens at once. */
type Prepared = { key: string; held: boolean; id?: number; url?: string; at: number; local?: boolean };

/** A prepared URL is used for 8 minutes (the server drops unopened casts after 10). */
const PREPARED_FOR = 8 * 60_000;

/** How often a cast the server started on a TV is checked. */
const TV_POLL = 15_000;

/**
 * CastProvider holds the one cast in progress (a game on a TV) for the
 * floating player and the pop-out page. A cast that the TV fetches by
 * itself (server-started TVs, Chromecast, one-tap AirPlay) keeps playing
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
  const airRef = useRef<AirPlayVideo>(null);
  const prepared = useRef<Prepared | null>(null);
  // The AirPlay cast waiting for the picker's choice.
  const airPending = useRef<CastState | null>(null);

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

  // A TV the server cast to: notice when it stops (turned off, another app,
  // the remote's stop button) so the player comes back.
  const tvCastId = state?.device === "tv" && state.status === "playing" ? state.id : undefined;
  useEffect(() => {
    if (!tvCastId) return;
    const t = setInterval(() => {
      void getCast(tvCastId).then(
        (c) => {
          const cur = stateRef.current;
          if (c || cur?.id !== tvCastId) return;
          setState(null);
          setNotice(`${castDeviceLabel(cur)} stopped playing.`);
        },
        () => undefined,
      );
    }, TV_POLL);
    return () => clearInterval(t);
  }, [tvCastId, setState]);

  // One-tap AirPlay: the hidden video goes to the TV once a device is
  // chosen, and the player comes back when AirPlay ends.
  useEffect(() => {
    const v = airRef.current;
    if (!v) return;
    const onWireless = () => {
      const pending = airPending.current;
      if (v.webkitCurrentPlaybackTargetIsWireless) {
        if (!pending) return;
        airPending.current = null;
        prepared.current = null;
        const prev = stateRef.current;
        if (prev?.id && prev.id !== pending.id) void stopCast(prev.id).catch(() => undefined);
        setState(pending);
        v.play().catch(() => {
          // Safari wants a tap to start sound: the panel offers one.
          if (stateRef.current === pending) setState({ ...pending, needsTap: true });
        });
        return;
      }
      const cur = stateRef.current;
      if (cur?.device === "airplay" && cur.hidden) {
        v.pause();
        v.removeAttribute("src");
        v.load();
        if (cur.id) void stopCast(cur.id).catch(() => undefined);
        setState(null);
      }
    };
    v.addEventListener("webkitcurrentplaybacktargetiswirelesschanged", onWireless);
    return () => v.removeEventListener("webkitcurrentplaybacktargetiswirelesschanged", onWireless);
  }, [setState]);

  const prepareAirPlay = useCallback(
    (target: DockTarget, held: boolean) => {
      if (!support.airplay) return;
      const key = airplayKey(target);
      // A player that is Safari's own (iPhone, iPad) has AirPlay already.
      if (document.querySelector(`video[data-rw-airplay="${key}"]`)) return;
      const p = prepared.current;
      if (p && p.key === key && p.held === held && Date.now() - p.at < PREPARED_FOR) return;
      if (p?.id && stateRef.current?.id !== p.id) void stopCast(p.id).catch(() => undefined);
      const next: Prepared = { key, held, at: Date.now() };
      prepared.current = next;
      createCast({ kind: target.kind, id: target.id, held }).then(
        (c) => {
          if (prepared.current !== next) return void stopCast(c.id).catch(() => undefined);
          next.id = c.id;
          next.url = c.url;
          next.local = c.local;
          const v = airRef.current;
          if (v && !airPending.current && !(stateRef.current?.device === "airplay" && stateRef.current.hidden)) v.src = c.url;
        },
        () => {
          if (prepared.current === next) prepared.current = null;
        },
      );
    },
    [support.airplay],
  );

  const start = useCallback(
    (device: CastDevice, target: DockTarget, title: string, held: boolean, preset = "", tv?: ServerTV) => {
      const prev = stateRef.current;
      const base: CastState = {
        device,
        target,
        title,
        preset,
        status: "starting",
        tv,
        deviceName: tv?.name,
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
      const replacePrev = (id: number) => {
        // The same TV now plays something else: end the old cast's URL.
        if (prev?.id && prev.id !== id) void stopCast(prev.id).catch(() => undefined);
        if (prev?.device === "airplay" && prev.hidden) {
          const v = airRef.current;
          v?.pause();
        }
      };

      if (device === "tv") {
        if (!tv) return;
        setState(base);
        createCast({ kind: target.kind, id: target.id, held, preset, device: tv.id, title }).then((c) => {
          if (stateRef.current !== base) return void stopCast(c.id).catch(() => undefined);
          replacePrev(c.id);
          setState({ ...base, id: c.id, url: c.url, status: "playing", deviceName: c.device ?? tv.name });
        }, fail);
        return;
      }

      if (device === "airplay") {
        // Safari's own player (iPhone, iPad) hands its stream to AirPlay itself.
        const native = document.querySelector<AirPlayVideo>(`video[data-rw-airplay="${airplayKey(target)}"]`);
        if (native?.webkitShowPlaybackTargetPicker && !preset) {
          native.webkitShowPlaybackTargetPicker();
          return;
        }
        // A URL made when the menu opened: the picker opens on this tap.
        const p = prepared.current;
        const v = airRef.current;
        if (!preset && v?.webkitShowPlaybackTargetPicker && p?.url && p.key === airplayKey(target) && Date.now() - p.at < PREPARED_FOR) {
          if (v.getAttribute("src") !== p.url) v.src = p.url;
          airPending.current = {
            ...base,
            id: p.id,
            url: p.url,
            status: "playing",
            hidden: true,
            deviceName: "AirPlay",
            warning: p.local ? localWarning : undefined,
          };
          v.webkitShowPlaybackTargetPicker();
          return;
        }
        // Otherwise the player is swapped for Safari's, with its own button.
        setState(base);
        createCast({ kind: target.kind, id: target.id, held, preset }).then((c) => {
          replacePrev(c.id);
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
          replacePrev(id);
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
    if (cur.device === "airplay" && cur.hidden) {
      const v = airRef.current;
      if (v) {
        v.pause();
        v.removeAttribute("src");
        v.load();
      }
    }
  }, [setState]);

  const resumeAirPlay = useCallback(() => {
    const v = airRef.current;
    const cur = stateRef.current;
    if (!v || !cur) return;
    void v.play().then(
      () => {
        if (stateRef.current === cur) setState({ ...cur, needsTap: false });
      },
      () => undefined,
    );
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
      prepareAirPlay,
      resumeAirPlay,
      stop,
      loadSdk,
      registerView,
      showNotice: setNotice,
    }),
    [support, found, sdkState, state, notice, start, prepareAirPlay, resumeAirPlay, stop, loadSdk, registerView],
  );

  const detached = !!state && (state.device !== "airplay" || !!state.hidden);
  return (
    <CastCtx value={value}>
      {children}
      {support.airplay && (
        // Plays one-tap AirPlay casts: Safari hands it to the TV, so it
        // never shows here (off screen, not display:none, which AirPlay skips).
        <video
          ref={airRef}
          preload="none"
          playsInline
          x-webkit-airplay="allow"
          aria-hidden="true"
          tabIndex={-1}
          className="pointer-events-none fixed top-0 -left-[200px] h-px w-px opacity-0"
        />
      )}
      {((detached && views === 0) || notice) && <CastBar />}
    </CastCtx>
  );
}

/** CastBar shows a cast while no player shows it, and short notices. */
function CastBar() {
  const { state, notice, stop } = useCast();
  const detached = !!state && (state.device !== "airplay" || !!state.hidden);
  return (
    <div className="rw-pop fixed bottom-4 left-4 z-50 flex max-w-[92vw] items-center gap-2 rounded-full border border-[#2a2a30] bg-[#141417] py-1.5 pr-1.5 pl-3 text-sm shadow-2xl shadow-black/80 ring-1 ring-accent/25">
      {state?.device === "airplay" ? <AirPlayIcon size={16} /> : <CastIcon size={16} />}
      {state && detached ? (
        <>
          <span className="min-w-0 truncate">
            {state.status === "error" ? (
              state.error
            ) : (
              <>
                {state.status === "starting" ? "Starting" : "Casting"} <span className="font-semibold text-strong">{state.title}</span> to{" "}
                {castDeviceLabel(state)}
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

/** CastButtons is the Cast button for what a player plays: one menu with the
 * TVs the server casts to, AirPlay (Safari) and Chrome's own cast. While it
 * is cast, the button is lit. */
export function CastButtons({ target, title, held = true, className }: { target: DockTarget; title: string; held?: boolean; className: string }) {
  const { state } = useCast();
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  const casting = isCasting(state, target) ? state : null;
  const lit = "!bg-accent !text-white";
  const label = casting ? `Casting to ${castDeviceLabel(casting)}` : "Cast to a TV";
  return (
    <>
      <button
        ref={btn}
        type="button"
        className={`${className} ${casting ? lit : ""}`}
        onClick={() => setOpen((o) => !o)}
        title={label}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={open}
      >
        {casting?.device === "airplay" ? <AirPlayIcon /> : <CastIcon />}
      </button>
      {open && <CastMenu anchor={btn} target={target} title={title} held={held} onClose={() => setOpen(false)} />}
    </>
  );
}

/** Where the menu sits: under its button, or a sheet at the bottom on phones. */
function useMenuPlace(anchor: React.RefObject<HTMLElement | null>) {
  const [place, setPlace] = useState<{ top: number; right: number } | null>(null);
  useLayoutEffect(() => {
    const update = () => {
      const el = anchor.current;
      if (!el || window.innerWidth < 640) return setPlace(null);
      const r = el.getBoundingClientRect();
      const top = r.bottom + 8 + 360 > window.innerHeight ? Math.max(8, r.top - 8 - 360) : r.bottom + 8;
      setPlace({ top, right: Math.max(8, document.documentElement.clientWidth - r.right) });
    };
    update();
    window.addEventListener("resize", update);
    return () => window.removeEventListener("resize", update);
  }, [anchor]);
  return place;
}

function CastMenu({
  anchor,
  target,
  title,
  held,
  onClose,
}: {
  anchor: React.RefObject<HTMLButtonElement | null>;
  target: DockTarget;
  title: string;
  held: boolean;
  onClose: () => void;
}) {
  const { support, sdk, chromecastFound, state, start, stop, loadSdk, prepareAirPlay } = useCast();
  const user = useUser();
  const admin = user.role === "admin";
  const tvs = useCastTVs(true);
  const scan = useScanCastTVs();
  const remove = useRemoveCastTV();
  const ref = useRef<HTMLDivElement>(null);
  const place = useMenuPlace(anchor);
  const casting = isCasting(state, target) ? state : null;
  const blocked = chromecastBlocked(support, sdk);
  const [adding, setAdding] = useState(false);

  useEffect(loadSdk, [loadSdk]);
  useEffect(() => prepareAirPlay(target, held), [prepareAirPlay, target, held]);
  useEffect(() => {
    const onDown = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!ref.current?.contains(t) && !anchor.current?.contains(t)) onClose();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("pointerdown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [anchor, onClose]);

  const pick = (fn: () => void) => {
    fn();
    onClose();
  };
  const list = tvs.data ?? [];
  const row =
    "flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-sm transition-colors hover:bg-panel-hover disabled:opacity-50 disabled:hover:bg-transparent";
  const style = place ? { top: place.top, right: place.right } : undefined;

  return createPortal(
    <div
      ref={ref}
      role="dialog"
      aria-label="Cast to a TV"
      style={style}
      // React events bubble out of portals: keep the player's title bar
      // from treating these as drags or double clicks.
      onPointerDown={(e) => e.stopPropagation()}
      onClick={(e) => e.stopPropagation()}
      onDoubleClick={(e) => e.stopPropagation()}
      className={`rw-pop fixed z-[70] flex max-h-[min(70vh,28rem)] flex-col overflow-hidden rounded-2xl border border-[#2a2a30] bg-panel shadow-2xl shadow-black/80 ${
        place ? "w-80" : "inset-x-2 bottom-[max(0.5rem,env(safe-area-inset-bottom))]"
      }`}
    >
      <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
        <h3 className="flex-1 truncate font-display text-base font-bold text-strong">Cast to a TV</h3>
        <button type="button" onClick={onClose} className="rounded-lg p-1.5 text-muted hover:bg-panel-hover hover:text-strong" aria-label="Close">
          <CloseIcon />
        </button>
      </div>
      <div className="flex min-h-0 flex-col gap-3 overflow-y-auto px-2 py-2">
        {casting && (
          <div className="flex items-center gap-2 rounded-lg bg-accent-soft px-2.5 py-2 text-sm">
            <span className="min-w-0 flex-1 truncate">
              {casting.status === "starting" ? "Starting on " : "Playing on "}
              <span className="font-semibold text-strong">{castDeviceLabel(casting)}</span>
            </span>
            <Button variant="primary" onClick={() => pick(stop)}>
              Stop casting
            </Button>
          </div>
        )}

        <section>
          <h4 className="flex items-center gap-2 px-2.5 pb-1 text-xs font-medium uppercase tracking-wide text-muted">
            <span className="flex-1">TVs</span>
            <button
              type="button"
              className="normal-case tracking-normal hover:text-strong disabled:opacity-50"
              disabled={scan.isPending}
              onClick={() => scan.mutate()}
              title="Look for Chromecasts and Google TVs on the network again"
            >
              {scan.isPending ? "Looking…" : "Look again"}
            </button>
          </h4>
          {tvs.isLoading && <p className="px-2.5 py-1 text-sm text-muted">Looking for TVs…</p>}
          {tvs.isError && <p className="px-2.5 py-1 text-sm text-accent-fg">Couldn&apos;t list TVs.</p>}
          <ul>
            {list.map((tv) => {
              const on = casting?.device === "tv" && casting.tv?.id === tv.id;
              return (
                <li key={tv.id} className="group flex items-center">
                  <button
                    type="button"
                    className={`${row} ${on ? "bg-accent-soft" : ""}`}
                    disabled={on}
                    onClick={() => pick(() => start("tv", target, title, held, casting?.preset ?? "", { id: tv.id, name: tv.name }))}
                    title={`${tv.name} (${tv.host})`}
                  >
                    <TvIcon size={18} />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium text-strong">{tv.name}</span>
                      <span className="block truncate text-xs text-muted">
                        {[tv.model, tv.saved && !tv.found ? tv.host : ""].filter(Boolean).join(" · ") || "Chromecast"}
                      </span>
                    </span>
                    {on && <span className="text-xs text-accent-fg">playing</span>}
                  </button>
                  {admin && tv.saved && (
                    <button
                      type="button"
                      className="ml-1 rounded p-1 text-muted opacity-60 hover:text-strong group-hover:opacity-100"
                      onClick={() => remove.mutate(tv.id)}
                      title={`Forget ${tv.name}`}
                      aria-label={`Forget ${tv.name}`}
                    >
                      <CloseIcon size={14} />
                    </button>
                  )}
                </li>
              );
            })}
          </ul>
          {!tvs.isLoading && list.length === 0 && (
            <p className="px-2.5 py-1 text-xs text-muted">
              No Chromecast or Google TV found.{" "}
              {admin
                ? "Riskwatch looks on the network your device is on. If your TV is on another one, add it by its IP address (Google Home app → the TV → settings → Device information)."
                : "Riskwatch looks on the network your device is on (only at home: away, use AirPlay or Chrome's cast menu)."}
            </p>
          )}
          {admin &&
            (adding ? (
              <AddTV onDone={() => setAdding(false)} />
            ) : (
              <button type="button" className="px-2.5 pt-1 text-xs text-accent-fg hover:underline" onClick={() => setAdding(true)}>
                Add a TV by IP address
              </button>
            ))}
        </section>

        {(support.airplay || support.chromecast !== "no") && (
          <section>
            <h4 className="px-2.5 pb-1 text-xs font-medium uppercase tracking-wide text-muted">From this browser</h4>
            {support.airplay && (
              <button type="button" className={row} onClick={() => pick(() => start("airplay", target, title, held))}>
                <AirPlayIcon size={18} />
                <span className="min-w-0 flex-1">
                  <span className="block font-medium text-strong">AirPlay</span>
                  <span className="block text-xs text-muted">Apple TV and AirPlay TVs</span>
                </span>
              </button>
            )}
            {support.chromecast !== "no" && (
              <button
                type="button"
                className={row}
                disabled={!!blocked}
                onClick={() => pick(() => start("chromecast", target, title, held))}
                title={blocked || undefined}
              >
                <MonitorIcon size={18} />
                <span className="min-w-0 flex-1">
                  <span className="block font-medium text-strong">Chrome&apos;s cast menu</span>
                  <span className="block text-xs text-muted">
                    {blocked ? blocked : chromecastFound ? "A Chromecast is nearby" : "Uses this browser's own casting"}
                  </span>
                </span>
              </button>
            )}
          </section>
        )}
      </div>
    </div>,
    document.body,
  );
}

/** AddTV saves a TV by its IP address (admins). */
function AddTV({ onDone }: { onDone: () => void }) {
  const add = useAddCastTV();
  const [host, setHost] = useState("");
  const [name, setName] = useState("");
  return (
    <form
      className="mt-1 flex flex-col gap-1.5 rounded-lg border border-border bg-field/40 p-2.5"
      onSubmit={(e) => {
        e.preventDefault();
        add.mutate({ host, name: name.trim() || undefined }, { onSuccess: onDone });
      }}
    >
      <Input autoFocus inputMode="decimal" placeholder="IP address, like 192.168.1.40" value={host} onChange={(e) => setHost(e.target.value)} />
      <Input placeholder="Name (optional)" value={name} maxLength={80} onChange={(e) => setName(e.target.value)} />
      {add.isError && <p className="text-xs text-accent-fg">{castError(add.error)}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" variant="primary" disabled={!host.trim() || add.isPending}>
          {add.isPending ? "Checking…" : "Add TV"}
        </Button>
      </div>
    </form>
  );
}

/** CastView shows what a player plays, or, while that is being cast, the
 * cast instead: a panel while the TV plays, or the AirPlay player (Safari
 * plays the cast URL and hands it to the TV) when AirPlay couldn't open in
 * one tap. */
export function CastView({ target, compact = false, children }: { target: DockTarget; compact?: boolean; children: ReactNode }) {
  const { state, registerView } = useCast();
  const mine = isCasting(state, target);
  useEffect(() => (mine ? registerView() : undefined), [mine, registerView]);
  if (!state || !mine) return <>{children}</>;
  if (state.device === "airplay" && state.url && !state.hidden) return <AirPlayPlayer state={state} url={state.url} compact={compact} />;
  return <CastPanel state={state} compact={compact} />;
}

function CastPanel({ state, compact }: { state: CastState; compact: boolean }) {
  const { start, stop, resumeAirPlay } = useCast();
  const transcode = useTranscode();
  const presets = transcode.data?.presets.filter((p) => p.available) ?? [];
  const device = castDeviceLabel(state);
  // One-tap AirPlay plays the original stream; other casts can switch.
  const canConvert = !(state.device === "airplay" && state.hidden);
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
        {state.needsTap && (
          <Button variant="primary" onClick={resumeAirPlay}>
            Play on TV
          </Button>
        )}
        {state.status === "error" && (
          <Button onClick={() => start(state.device, state.target, state.title, true, state.preset, state.tv)}>Try again</Button>
        )}
        <Button variant={state.needsTap ? "default" : "primary"} onClick={stop}>
          {state.status === "error" ? "Back to this screen" : "Stop casting"}
        </Button>
      </div>
      {!compact && canConvert && presets.length > 0 && state.status !== "starting" && (
        <label
          className="flex items-center gap-2 text-xs text-muted"
          title="If the TV shows nothing or has no sound, a converted stream usually plays"
        >
          Stream
          <Select
            className="!py-0.5 text-xs"
            value={state.preset}
            onChange={(e) => start(state.device, state.target, state.title, true, e.target.value, state.tv)}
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
