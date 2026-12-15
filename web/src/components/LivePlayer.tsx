import { useEffect, useRef, useState } from "react";
import type Mpegts from "mpegts.js";
import { useTranscode } from "../api/queries";
import { codecName, codecProblem, fallbackPreset, statusProblem, streamWatchURL, watchURL, type PlayerProblem } from "../lib/player";
import { Button, Select } from "./ui";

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
export function LivePlayer({ channelId, streamId, externalHref }: { channelId: number; streamId?: number; externalHref?: string }) {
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
        onRetry={() => setSession((n) => n + 1)}
        onUnsupported={(codecs) => {
          const next = fallbackPreset(codecs, available, current.name);
          if (next) setPreset({ channelId, streamId, name: next, auto: true });
          return next !== "";
        }}
      />
      {presets.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted">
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

/** PlayerView plays a channel, or one feed of an event when streamId is set. */
function PlayerView({
  channelId,
  streamId,
  preset,
  externalHref,
  onRetry,
  onUnsupported,
}: {
  channelId: number;
  streamId?: number;
  preset: string;
  externalHref?: string;
  onRetry: () => void;
  /** Called when the browser can't decode the stream; true if a converted stream will be tried instead. */
  onUnsupported: (codecs: Codecs) => boolean;
}) {
  const videoRef = useRef<HTMLVideoElement>(null);
  const [state, setState] = useState<State>({ kind: "loading" });
  const [codecs, setCodecs] = useState<string[]>([]);
  // The error handler reads the latest codecs without restarting playback.
  const codecsRef = useRef<Codecs>({ video: "", audio: "" });
  const unsupportedRef = useRef(onUnsupported);
  useEffect(() => {
    unsupportedRef.current = onUnsupported;
  });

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
          liveBufferLatencyChasing: true,
          liveBufferLatencyMaxLatency: 4,
          liveBufferLatencyMinRemain: 1.5,
          autoCleanupSourceBuffer: true,
          lazyLoad: false,
        },
      );
      player = p;
      p.on(mpegts.Events.MEDIA_INFO, (info: Mpegts.MSEPlayerMediaInfo) => {
        const c = { video: codecName(info.videoCodec), audio: codecName(info.audioCodec) };
        codecsRef.current = c;
        setCodecs([c.video, c.audio].filter(Boolean));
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

    const onPlaying = () => {
      reconnects = 0;
      setState({ kind: "playing" });
    };
    video.addEventListener("playing", onPlaying);
    void start();
    return () => {
      stopped = true;
      clearTimeout(retryTimer);
      video.removeEventListener("playing", onPlaying);
      teardown();
      // Drop the media source so the browser releases the stream at once.
      video.removeAttribute("src");
      video.load();
    };
  }, [channelId, streamId, preset]);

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
      <div className="relative aspect-video w-full overflow-hidden rounded-lg border border-border bg-black">
        <video
          ref={videoRef}
          className="h-full w-full"
          controls={state.kind === "playing"}
          playsInline
          onPause={(e) => {
            // Live only: resuming jumps back to the live edge instead of
            // playing a stale buffer.
            const v = e.currentTarget;
            const end = v.buffered.length ? v.buffered.end(v.buffered.length - 1) : 0;
            v.dataset.pausedAt = String(end);
          }}
          onPlay={(e) => {
            const v = e.currentTarget;
            const end = v.buffered.length ? v.buffered.end(v.buffered.length - 1) : 0;
            if (v.dataset.pausedAt && end - v.currentTime > 5) v.currentTime = Math.max(0, end - 1.5);
          }}
        />
        {overlay && <div className="absolute inset-0 flex items-center justify-center bg-black/70">{overlay}</div>}
      </div>
      <div className="flex items-center justify-between text-xs text-muted">
        <span>
          {state.kind === "playing" && <span className="mr-2 rounded bg-live px-1 text-[10px] font-semibold text-white">LIVE</span>}
          {codecs.length > 0 && codecs.join(" · ")}
          {preset && <span className="ml-2 rounded bg-panel-hover px-1 text-[10px]">converted</span>}
        </span>
        <span>Live only. Nothing is recorded.</span>
      </div>
    </div>
  );
}
