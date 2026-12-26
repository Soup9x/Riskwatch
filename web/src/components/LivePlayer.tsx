import { useEffect, useRef, useState } from "react";
import type Mpegts from "mpegts.js";
import { createCast, stopCast, useAVSync, useMarkWaitingScreen, useSetAVSync, useTranscode } from "../api/queries";
import { describeOffset, fromOffset, toOffset, type SoundTiming } from "../lib/avsync";
import { castError } from "../lib/cast";
import {
  codecName,
  codecProblem,
  fallbackPreset,
  prefersNativeHls,
  sameOriginPath,
  statusProblem,
  streamWatchURL,
  watchURL,
  type PlayerProblem,
} from "../lib/player";
import { isIOS } from "../lib/push";
import { useUser } from "../lib/user";
import { Button, Checkbox, Input, Select, Toggle } from "./ui";

type State =
  | { kind: "loading" }
  | { kind: "playing" }
  | { kind: "blocked" } // autoplay with sound was refused; needs a click
  | { kind: "reconnecting"; attempt: number }
  | { kind: "error"; problem: PlayerProblem };

/** How often a dropped connection is reopened before giving up. The server's
 * relay already fails over between the channel's streams, so this only
 * covers the browser's own connection. */
const MAX_RECONNECTS = 3;

type Codecs = { video: string; audio: string };

/**
 * LivePlayer plays a channel live in the page. The server sends MPEG-TS
 * through the shared-connection proxy and mpegts.js remuxes it to fragmented
 * MP4 for Media Source Extensions. When the browser can't decode a channel
 * (MPEG-2 video, AC-3 audio) and the server has FFmpeg, it switches to a
 * server preset that converts it. It is live only: there is no recording,
 * timeshift or DVR.
 */
export function LivePlayer({
  channelId,
  streamId,
  externalHref,
  audio = true,
  compact = false,
}: {
  channelId: number;
  streamId?: number;
  externalHref?: string;
  /** false mutes this player without restarting it (multiview: only the focused tile has sound). */
  audio?: boolean;
  /** compact leaves out the format line and stream menu, for multiview tiles. */
  compact?: boolean;
}) {
  // Bumped by "Try again": a new key mounts a fresh player.
  const [session, setSession] = useState(0);
  const [preset, setPreset] = useState({ channelId, streamId, name: "", auto: false });
  const transcode = useTranscode();
  const presets = transcode.data?.presets.filter((p) => p.available) ?? [];
  const available = new Set(presets.map((p) => p.name));
  // A different channel or feed starts from the original stream again.
  const current =
    preset.channelId === channelId && preset.streamId === streamId ? preset : { channelId, streamId, name: "", auto: false };
  const label = presets.find((p) => p.name === current.name)?.label;

  return (
    <div className="flex flex-col gap-2">
      <PlayerView
        key={`${channelId}:${streamId ?? 0}:${session}:${current.name}`}
        channelId={channelId}
        streamId={streamId}
        preset={current.name}
        externalHref={externalHref}
        audio={audio}
        compact={compact}
        onFixAudio={
          available.has("audio-aac") && current.name === ""
            ? () => setPreset({ channelId, streamId, name: "audio-aac", auto: true })
            : undefined
        }
        onRetry={() => setSession((n) => n + 1)}
        onUnsupported={(codecs) => {
          const next = fallbackPreset(codecs, available, current.name);
          if (next) setPreset({ channelId, streamId, name: next, auto: true });
          return next !== "";
        }}
      />
      {presets.length > 0 && !compact && (
        <div className="rw-player-extra flex flex-wrap items-center gap-2 text-xs text-muted">
          <label className="flex items-center gap-2">
            Stream
            <Select
              className="!py-0.5 text-xs"
              value={current.name}
              onChange={(e) => setPreset({ channelId, streamId, name: e.target.value, auto: false })}
            >
              <option value="">Original</option>
              {presets.map((p) => (
                <option key={p.name} value={p.name} title={p.description}>
                  {p.label}
                </option>
              ))}
            </Select>
          </label>
          {current.auto && label && <span>This browser can&apos;t play the original format, so the server is converting it ({label}).</span>}
        </div>
      )}
    </div>
  );
}

/** nativeHlsHere: this device would use Safari's own player (see prefersNativeHls). */
function nativeHlsHere(compact: boolean): boolean {
  if (typeof document === "undefined") return false;
  const ios = isIOS(navigator.userAgent, navigator.platform, navigator.maxTouchPoints);
  const canPlayHls = document.createElement("video").canPlayType("application/vnd.apple.mpegurl") !== "";
  return prefersNativeHls({ ios, canPlayHls }, compact);
}

const VOLUME_KEY = "riskwatch.player.volume";

function loadVolume(): { volume: number; muted: boolean } {
  try {
    const v = JSON.parse(localStorage.getItem(VOLUME_KEY) ?? "null") as { volume?: unknown; muted?: unknown } | null;
    if (v && typeof v.volume === "number" && v.volume >= 0 && v.volume <= 1) return { volume: v.volume, muted: v.muted === true };
  } catch {
    // ignore a bad saved value
  }
  return { volume: 1, muted: false };
}

function saveVolume(volume: number, muted: boolean) {
  try {
    localStorage.setItem(VOLUME_KEY, JSON.stringify({ volume, muted }));
  } catch {
    // private mode: not remembered
  }
}

/** decodesNoAudio: the browser has played video but decoded no audio at all
 * (Chrome/Edge and Firefox expose counters for this; others are assumed fine). */
function decodesNoAudio(v: HTMLVideoElement): boolean {
  const c = v as HTMLVideoElement & { webkitAudioDecodedByteCount?: number; webkitVideoDecodedByteCount?: number; mozHasAudio?: boolean };
  if (typeof c.webkitAudioDecodedByteCount === "number") {
    return c.webkitAudioDecodedByteCount === 0 && (c.webkitVideoDecodedByteCount ?? 0) > 0;
  }
  if (typeof c.mozHasAudio === "boolean") return !c.mozHasAudio;
  return false;
}

/** PlayerView plays a channel, or one feed of an event when streamId is set. */
function PlayerView({
  channelId,
  streamId,
  preset,
  externalHref,
  audio,
  compact,
  onFixAudio,
  onRetry,
  onUnsupported,
}: {
  channelId: number;
  streamId?: number;
  preset: string;
  externalHref?: string;
  audio: boolean;
  compact: boolean;
  /** Switches to a server preset that converts the audio, when one exists. */
  onFixAudio?: () => void;
  onRetry: () => void;
  /** Called when the browser can't decode the stream; true if a converted stream will be tried instead. */
  onUnsupported: (codecs: Codecs) => boolean;
}) {
  const videoRef = useRef<HTMLVideoElement>(null);
  const [state, setState] = useState<State>({ kind: "loading" });
  const [codecs, setCodecs] = useState<string[]>([]);
  // "none": the stream has no audio the browser could decode.
  // "missing": no audio track at all; "silent": a track nothing could decode.
  const [noAudio, setNoAudio] = useState<"" | "missing" | "silent">("");
  const [muted, setMuted] = useState(false);
  const [soundOpen, setSoundOpen] = useState(false);
  // Safari's own HLS player on iPhone/iPad, decided once per player.
  const [native] = useState(() => nativeHlsHere(compact));
  // The error handler reads the latest codecs without restarting playback.
  const codecsRef = useRef<Codecs>({ video: "", audio: "" });
  const unsupportedRef = useRef(onUnsupported);
  useEffect(() => {
    unsupportedRef.current = onUnsupported;
  });
  // Whether this player has the sound. A muted multiview tile must not
  // save its muting as the user's volume choice.
  const audioRef = useRef(audio);
  useEffect(() => {
    if (audioRef.current === audio) return; // set up by the start effect
    audioRef.current = audio;
    const v = videoRef.current;
    if (!v) return;
    if (!audio) {
      v.muted = true;
      return;
    }
    const saved = loadVolume();
    v.volume = saved.volume;
    v.muted = saved.muted; // volumechange updates the mute button
    // Unmuting needs a play() that the browser may have refused while
    // muted autoplay was allowed; the click that focused this tile counts.
    if (v.paused) void v.play().catch(() => undefined);
  }, [audio]);

  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    let player: Mpegts.Player | null = null;
    let stopped = false;
    let reconnects = 0;
    let retryTimer: ReturnType<typeof setTimeout> | undefined;

    const teardown = () => {
      if (!player) return;
      const p = player;
      player = null;
      try {
        p.pause();
        p.unload();
        p.detachMediaElement();
        p.destroy();
      } catch {
        // already torn down
      }
    };

    // Safari's own player: an HLS playlist cut by the server from the same
    // relay (no extra provider connection), released when the player closes.
    let castId = 0;
    const startNative = async () => {
      try {
        const sess = await createCast({
          kind: streamId ? "stream" : "channel",
          id: streamId ?? channelId,
          preset,
          client: "phone",
        });
        if (stopped) {
          void stopCast(sess.id).catch(() => undefined);
          return;
        }
        castId = sess.id;
        video.dataset.native = "1";
        video.src = sameOriginPath(sess.url);
        try {
          await video.play();
        } catch {
          if (!stopped) setState({ kind: "blocked" });
        }
      } catch (err) {
        if (!stopped) setState({ kind: "error", problem: { message: castError(err), retry: true, external: true } });
      }
    };
    const onNativeError = () => {
      if (stopped || !castId) return;
      setState({ kind: "error", problem: { message: "The stream stopped. It may have ended, or the connection dropped.", retry: true, external: true } });
    };

    const start = async () => {
      const { default: mpegts } = await import("mpegts.js");
      if (stopped) return;
      if (!mpegts.isSupported() || !mpegts.getFeatureList().mseLivePlayback) {
        setState({
          kind: "error",
          problem: { message: "This browser can't play live streams in the page. Open the channel in an external player instead.", retry: false, external: true },
        });
        return;
      }
      mpegts.LoggingControl.applyConfig({ enableDebug: false, enableVerbose: false, enableInfo: false, enableWarn: false });
      const p = mpegts.createPlayer(
        {
          type: "mpegts",
          isLive: true,
          url: streamId ? streamWatchURL(streamId, window.location.href, preset) : watchURL(channelId, window.location.href, preset),
        },
        {
          enableWorker: true,
          enableStashBuffer: true,
          stashInitialSize: 384 * 1024,
          // Provider streams (HLS relayed as TS) arrive a segment at a
          // time, so the buffer swings by several seconds. Jumping to the
          // live edge whenever it passed 4 s emptied it before the next
          // segment came: a stall every few seconds. Instead, play slightly
          // faster when far behind and never jump.
          liveBufferLatencyChasing: false,
          liveSync: true,
          liveSyncMaxLatency: 20,
          liveSyncTargetLatency: 12,
          liveSyncPlaybackRate: 1.1,
          autoCleanupSourceBuffer: true,
          lazyLoad: false,
        },
      );
      player = p;
      p.on(mpegts.Events.MEDIA_INFO, (info: Mpegts.MSEPlayerMediaInfo) => {
        const c = { video: codecName(info.videoCodec), audio: codecName(info.audioCodec) };
        codecsRef.current = c;
        setCodecs([c.video, c.audio].filter(Boolean));
        if (info.hasAudio === false) setNoAudio("missing");
        // No video track usually means one mpegts.js can't read (MPEG-2).
        if (info.hasVideo === false && !stopped && unsupportedRef.current(c)) {
          stopped = true;
          teardown();
        }
      });
      p.on(mpegts.Events.ERROR, (type: string, detail: string, info?: { code?: number }) => {
        if (stopped) return;
        teardown();
        if (detail === mpegts.ErrorDetails.NETWORK_STATUS_CODE_INVALID) {
          setState({ kind: "error", problem: statusProblem(info?.code ?? 0) });
          return;
        }
        if (type === mpegts.ErrorTypes.MEDIA_ERROR) {
          if (unsupportedRef.current(codecsRef.current)) return;
          const c = codecsRef.current;
          setState({ kind: "error", problem: codecProblem([c.video, c.audio]) });
          return;
        }
        // The connection dropped: reconnect a few times, then give up.
        if (reconnects < MAX_RECONNECTS) {
          reconnects++;
          setState({ kind: "reconnecting", attempt: reconnects });
          retryTimer = setTimeout(() => void start(), 1500 * reconnects);
          return;
        }
        setState({ kind: "error", problem: { message: "The stream stopped and couldn't be reconnected.", retry: true, external: true } });
      });
      p.attachMediaElement(video);
      p.load();
      try {
        await p.play();
        if (!stopped) setState({ kind: "playing" });
      } catch {
        // Browsers refuse autoplay with sound without a recent click.
        if (!stopped && player === p) setState({ kind: "blocked" });
      }
    };

    // Restore the volume and mute choice from the last stream.
    const saved = loadVolume();
    video.volume = saved.volume;
    video.muted = saved.muted || !audioRef.current;
    setMuted(saved.muted || saved.volume === 0);
    let audioCheck: ReturnType<typeof setTimeout> | undefined;
    const onPlaying = () => {
      reconnects = 0;
      setState({ kind: "playing" });
      clearTimeout(audioCheck);
      // A few seconds in, check that sound is actually being decoded.
      audioCheck = setTimeout(() => {
        if (!stopped && video && !video.paused && decodesNoAudio(video)) setNoAudio((n) => n || "silent");
      }, 6000);
    };
    video.addEventListener("playing", onPlaying);
    // Safari's own player doesn't always fire "playing" for a live HLS
    // stream: the picture moving is proof enough.
    let lastTime = -1;
    const onTimeUpdate = () => {
      if (stopped || video.paused) return;
      if (lastTime >= 0 && video.currentTime > lastTime) {
        video.removeEventListener("timeupdate", onTimeUpdate);
        onPlaying();
      }
      lastTime = video.currentTime;
    };
    // A picture that loaded but sits paused (play() neither started nor
    // refused, seen on iPhone) gets the Play button: a tap always starts it.
    let stuckTimer: ReturnType<typeof setTimeout> | undefined;
    const onLoaded = () => {
      clearTimeout(stuckTimer);
      stuckTimer = setTimeout(() => {
        if (!stopped && video.paused) setState((st) => (st.kind === "loading" ? { kind: "blocked" } : st));
      }, 4000);
    };
    if (native) {
      video.addEventListener("error", onNativeError);
      video.addEventListener("timeupdate", onTimeUpdate);
      video.addEventListener("loadeddata", onLoaded);
      void startNative();
    } else {
      void start();
    }
    return () => {
      stopped = true;
      clearTimeout(retryTimer);
      clearTimeout(audioCheck);
      video.removeEventListener("playing", onPlaying);
      video.removeEventListener("error", onNativeError);
      video.removeEventListener("timeupdate", onTimeUpdate);
      video.removeEventListener("loadeddata", onLoaded);
      clearTimeout(stuckTimer);
      if (castId) void stopCast(castId).catch(() => undefined);
      teardown();
      // Drop the media source so the browser releases the stream at once.
      video.removeAttribute("src");
      video.load();
    };
  }, [channelId, streamId, preset, native]);

  const overlay = (() => {
    switch (state.kind) {
      case "loading":
        return <span className="text-sm text-muted">Tuning in…</span>;
      case "reconnecting":
        return <span className="text-sm text-muted">Connection dropped. Reconnecting ({state.attempt}/{MAX_RECONNECTS})…</span>;
      case "blocked":
        return (
          <Button variant="primary" className="!px-4 !py-2 !text-base" onClick={() => void videoRef.current?.play().catch(() => undefined)}>
            ▶ Play
          </Button>
        );
      case "error":
        return (
          <div className="flex max-w-md flex-col items-center gap-3 px-6 text-center">
            <p className="text-sm">{state.problem.message}</p>
            <div className="flex gap-2">
              {state.problem.retry && (
                <Button variant="primary" onClick={onRetry}>
                  Try again
                </Button>
              )}
              {state.problem.external && externalHref && (
                <a href={externalHref} className="inline-flex items-center rounded-md border border-border bg-panel-hover px-2.5 py-1 text-sm font-medium hover:bg-border">
                  Open in external player
                </a>
              )}
            </div>
          </div>
        );
      default:
        return null;
    }
  })();

  return (
    <div className="flex flex-col gap-2">
      <div className={`relative aspect-video w-full overflow-hidden bg-black ${compact ? "" : "rounded-lg border border-border"}`}>
        <video
          ref={videoRef}
          className="h-full w-full"
          controls={state.kind === "playing" && (!compact || audio)}
          playsInline
          // Safari's player: AirPlay and picture in picture from its controls.
          x-webkit-airplay={native ? "allow" : undefined}
          // The Cast menu's AirPlay opens this player's own picker.
          data-rw-airplay={native ? (streamId ? `stream:${streamId}` : `channel:${channelId}`) : undefined}
          onVolumeChange={(e) => {
            const v = e.currentTarget;
            if (!audioRef.current) return;
            saveVolume(v.volume, v.muted);
            setMuted(v.muted || v.volume === 0);
          }}
          onPause={(e) => {
            // Live only: resuming jumps back to the live edge instead of
            // playing a stale buffer.
            const v = e.currentTarget;
            const end = v.buffered.length ? v.buffered.end(v.buffered.length - 1) : 0;
            v.dataset.pausedAt = String(end);
          }}
          onPlay={(e) => {
            const v = e.currentTarget;
            if (v.dataset.native) return; // Safari's player manages live HLS itself
            const end = v.buffered.length ? v.buffered.end(v.buffered.length - 1) : 0;
            if (v.dataset.pausedAt && end - v.currentTime > 5) v.currentTime = Math.max(0, end - 1.5);
          }}
        />
        {overlay && (
          <div
            className={`rw-player-overlay absolute inset-0 flex items-center justify-center bg-black/70 ${
              state.kind === "loading" || state.kind === "reconnecting" ? "pointer-events-none" : ""
            }`}
          >
            {overlay}
          </div>
        )}
      </div>
      {!compact && (
        <div className="rw-player-extra flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-muted">
          <span>
            {state.kind === "playing" && <span className="mr-2 rounded bg-live px-1 text-[10px] font-semibold text-on-accent">LIVE</span>}
            {codecs.length > 0 && codecs.join(" · ")}
            {native && state.kind === "playing" && <span>Safari player · AirPlay and picture in picture in its controls</span>}
            {preset && <span className="ml-2 rounded bg-panel-hover px-1 text-[10px]">converted</span>}
          </span>
          <span className="flex items-center gap-3">
            {state.kind === "playing" && (
              <button
                type="button"
                className={`rounded px-1.5 py-0.5 ${muted ? "bg-accent-soft text-accent-fg" : "hover:text-strong"}`}
                onClick={() => {
                  const v = videoRef.current;
                  if (!v) return;
                  if (v.muted || v.volume === 0) {
                    v.muted = false;
                    if (v.volume === 0) v.volume = 1;
                  } else {
                    v.muted = true;
                  }
                }}
                title={muted ? "Unmute" : "Mute"}
              >
                {muted ? "🔇 Muted: click to unmute" : "🔊 Sound on"}
              </button>
            )}
            {state.kind === "playing" && (
              <SoundSyncLink channelId={channelId} streamId={streamId} open={soundOpen} onToggle={() => setSoundOpen((o) => !o)} />
            )}
            {state.kind === "playing" && <WaitingScreenLink channelId={channelId} streamId={streamId} />}
            <span>Live only. Nothing is recorded.</span>
          </span>
        </div>
      )}
      {soundOpen && !compact && (
        <SoundSyncPanel channelId={channelId} streamId={streamId} onClose={() => setSoundOpen(false)} onApplied={onRetry} />
      )}
      {noAudio && state.kind === "playing" && !compact && (
        <div className="rw-player-extra rw-player-silent flex flex-wrap items-center gap-2 rounded-lg border border-warn/40 bg-warn/10 px-3 py-2 text-xs">
          <span>
            No sound is coming through: this stream has no audio track the browser can play
            {codecs.length > 1 ? ` (${codecs[codecs.length - 1]})` : ""}. Some providers send the sound separately, which
            the browser player can&apos;t combine yet.
          </span>
          {onFixAudio && noAudio === "silent" && (
            <Button className="!py-0.5 text-xs" onClick={onFixAudio}>
              Convert the audio
            </Button>
          )}
          {externalHref && (
            <a href={externalHref} className="text-accent-fg hover:underline">
              Open in external player
            </a>
          )}
        </div>
      )}
    </div>
  );
}

/**
 * WaitingScreenLink lets an admin say the picture is the provider's
 * "waiting for the live signal" screen: Riskwatch learns it from what the
 * stream showed in the last few minutes and moves the channel to another
 * stream. Undo dismisses it again.
 */
function WaitingScreenLink({ channelId, streamId }: { channelId: number; streamId?: number }) {
  const user = useUser();
  const mark = useMarkWaitingScreen();
  const [done, setDone] = useState<{ stream: number; pictures: number; others: number } | null>(null);
  if (user.role !== "admin") return null;
  const target = streamId ? { stream_id: streamId } : { channel_id: channelId };
  if (done) {
    return (
      <span className="flex items-center gap-2">
        <span className="text-strong">
          {done.others > 0
            ? `Marked as a waiting screen. Switching to ${done.others === 1 ? "the channel's other stream" : `one of the channel's ${done.others} other streams`}.`
            : streamId
              ? "Marked as a waiting screen."
              : "Marked as a waiting screen, but this channel has no other stream to switch to. Add backups in its channel editor."}
        </span>
        <button
          type="button"
          className="hover:text-strong hover:underline"
          disabled={mark.isPending}
          onClick={() => mark.mutate({ stream_id: done.stream, waiting: false }, { onSuccess: () => setDone(null) })}
        >
          Undo
        </button>
      </span>
    );
  }
  return (
    <span className="flex items-center gap-2">
      {mark.error && <span className="text-accent-fg">{mark.error.message}</span>}
      <button
        type="button"
        className="hover:text-strong hover:underline"
        disabled={mark.isPending}
        title="The provider's “temporarily unavailable / waiting for the live signal” picture? Riskwatch learns it and plays another stream instead."
        onClick={() =>
          mark.mutate({ ...target, waiting: true }, { onSuccess: (r) => setDone({ stream: r.stream_id, pictures: r.pictures, others: r.others }) })
        }
      >
        Waiting screen?
      </button>
    </span>
  );
}

/**
 * SoundSyncLink lets an admin fix a stream whose sound runs ahead of (or
 * behind) its picture. The offset is the provider stream's, so it applies to
 * everyone and every app; it shows here once set.
 */
function SoundSyncLink({ channelId, streamId, open, onToggle }: { channelId: number; streamId?: number; open: boolean; onToggle: () => void }) {
  const user = useUser();
  const admin = user.role === "admin";
  const sync = useAVSync(streamId ? { stream_id: streamId } : { channel_id: channelId }, admin);
  if (!admin) return null;
  const label = describeOffset(sync.data?.offset_ms ?? 0);
  return (
    <button
      type="button"
      className={`hover:text-strong hover:underline ${open ? "text-strong" : ""}`}
      title="Sound and picture out of step? Delay one of them for this stream, for everyone and every app."
      onClick={onToggle}
    >
      {label || "Sound out of sync?"}
    </button>
  );
}

function SoundSyncPanel({
  channelId,
  streamId,
  onClose,
  onApplied,
}: {
  channelId: number;
  streamId?: number;
  onClose: () => void;
  /** Restarts the player, so the new timing applies from a clean start. */
  onApplied: () => void;
}) {
  const sync = useAVSync(streamId ? { stream_id: streamId } : { channel_id: channelId }, true);
  const save = useSetAVSync();
  const [form, setForm] = useState<{ timing: SoundTiming; seconds: string; group: boolean } | null>(null);
  const data = sync.data;
  const f = form ?? (data ? { ...fromOffset(data.offset_ms), seconds: data.offset_ms ? String(Math.abs(data.offset_ms) / 1000) : "", group: false } : null);
  const apply = (offset: number) => {
    if (!data) return;
    save.mutate(
      { stream_id: data.stream_id, offset_ms: offset, group: f?.group ?? false },
      {
        onSuccess: () => {
          onClose();
          onApplied();
        },
      },
    );
  };
  return (
    <div className="rw-player-extra flex flex-col gap-2 rounded-lg border border-border bg-panel px-3 py-2 text-xs">
      {sync.isLoading && <span className="text-muted">Loading…</span>}
      {sync.error && <span className="text-accent-fg">{sync.error.message}</span>}
      {data && f && (
        <>
          <span className="text-muted">
            For <span className="text-strong">{data.stream_name}</span>. Riskwatch delays the early one, for everyone watching this
            stream in any app. The player restarts to apply it.
          </span>
          <div className="flex flex-wrap items-center gap-2">
            <span>The sound comes</span>
            <Toggle
              options={[
                { v: "early" as SoundTiming, label: "early" },
                { v: "late" as SoundTiming, label: "late" },
              ]}
              value={f.timing}
              onChange={(timing) => setForm({ ...f, timing })}
            />
            <span>by</span>
            <Input
              type="number"
              min={0}
              max={10}
              step={0.1}
              className="!w-20 !py-0.5 text-xs"
              value={f.seconds}
              placeholder="3"
              aria-label="Seconds"
              onChange={(e) => setForm({ ...f, seconds: e.target.value })}
            />
            <span>seconds</span>
          </div>
          {data.group_streams > 1 && (
            <Checkbox
              label={`All ${data.group_streams} streams in “${data.group}” (one service's slots usually share it)`}
              checked={f.group}
              onChange={(group) => setForm({ ...f, group })}
            />
          )}
          {save.error && <span className="text-accent-fg">{save.error.message}</span>}
          <div className="flex flex-wrap gap-2">
            <Button
              variant="primary"
              className="!py-0.5 text-xs"
              disabled={save.isPending || toOffset(f.timing, Number(f.seconds)) === 0}
              onClick={() => apply(toOffset(f.timing, Number(f.seconds)))}
            >
              Apply
            </Button>
            {data.offset_ms !== 0 && (
              <Button className="!py-0.5 text-xs" disabled={save.isPending} onClick={() => apply(0)}>
                Remove the delay
              </Button>
            )}
            <Button className="!py-0.5 text-xs" onClick={onClose}>
              Cancel
            </Button>
          </div>
        </>
      )}
    </div>
  );
}
