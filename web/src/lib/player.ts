/** Helpers for the built-in browser player (pure, so they are unit-tested). */

/** watchURL is the absolute URL of a channel's browser stream. It must be
 * absolute because the player fetches from a worker. */
export function watchURL(channelId: number, base: string, preset = ""): string {
  const u = new URL(`/api/v1/channels/${channelId}/watch`, base);
  if (preset) u.searchParams.set("preset", preset);
  return u.href;
}

/** Codecs (as named by codecName) that browsers play through MSE. */
const browserVideo = new Set(["H.264"]);
const browserAudio = new Set(["AAC", "MP3", "Opus"]);

/**
 * fallbackPreset picks the cheapest server preset that should make a channel
 * play after the browser refused it: only the audio when the video is fine,
 * else a full H.264 re-encode. It returns "" when nothing suitable is
 * available or a preset is already in use (so the player never loops).
 */
export function fallbackPreset(
  codecs: { video: string; audio: string },
  available: ReadonlySet<string>,
  current: string,
): string {
  if (current) return "";
  const videoOK = codecs.video !== "" && browserVideo.has(codecs.video);
  const audioOK = codecs.audio === "" || browserAudio.has(codecs.audio);
  if (videoOK && !audioOK && available.has("audio-aac")) return "audio-aac";
  if (available.has("browser")) return "browser";
  if (!audioOK && available.has("audio-aac")) return "audio-aac";
  return "";
}

/** streamWatchURL is the browser stream of one feed of an event. */
export function streamWatchURL(streamId: number, base: string, preset = ""): string {
  const u = new URL(`/api/v1/streams/${streamId}/watch`, base);
  if (preset) u.searchParams.set("preset", preset);
  return u.href;
}

export type PlayerProblem = {
  /** What the person sees. */
  message: string;
  /** Whether trying again might help without changing anything. */
  retry: boolean;
  /** Whether an external player (VLC etc.) is worth suggesting. */
  external: boolean;
};

/** statusProblem explains an HTTP status from the watch endpoint. */
export function statusProblem(status: number): PlayerProblem {
  switch (status) {
    case 401:
      return { message: "Your session has ended. Sign in again to watch.", retry: false, external: false };
    case 403:
      return { message: "This browser request was refused.", retry: false, external: false };
    case 404:
      return { message: "This channel is disabled or has no working streams right now.", retry: false, external: false };
    case 429:
      return {
        message: "You're already watching as many streams as your account allows. Stop another stream (or close its tab) and try again.",
        retry: true,
        external: false,
      };
    case 501:
      return { message: "This server can't convert streams (FFmpeg isn't installed).", retry: false, external: true };
    case 503:
      return {
        message: "Every provider for this channel is at its connection limit. Try again when someone stops watching.",
        retry: true,
        external: false,
      };
    default:
      return { message: "None of this channel's streams could be opened.", retry: true, external: true };
  }
}

/** codecProblem explains a format the browser can't decode. MPEG-2 video and
 * AC-3 audio are common on IPTV and most browsers can't play them. */
export function codecProblem(codecs: string[]): PlayerProblem {
  const known = codecs.filter(Boolean);
  const which = known.length > 0 ? ` (${known.join(", ")})` : "";
  return {
    message: `This channel's video or audio format${which} can't play in this browser. Open it in an external player instead.`,
    retry: false,
    external: true,
  };
}

/** codecName turns an RFC 6381 codec string into something readable. */
export function codecName(codec: string | undefined): string {
  if (!codec) return "";
  const c = codec.toLowerCase();
  if (c.startsWith("avc")) return "H.264";
  if (c.startsWith("hvc") || c.startsWith("hev")) return "H.265";
  if (c.startsWith("mp4a.40") || c === "mp4a") return "AAC";
  if (c === "mp3" || c.startsWith("mp4a.6b") || c.startsWith("mp4a.69")) return "MP3";
  if (c === "ac-3") return "AC-3";
  if (c === "ec-3") return "E-AC-3";
  if (c === "opus") return "Opus";
  return codec;
}

/**
 * prefersNativeHls: on iPhone and iPad a single player uses Safari's own HLS
 * player (an HLS playlist from POST /cast with client "phone") instead of
 * mpegts.js. Safari's player has picture in picture, AirPlay, lock-screen
 * controls and keeps sound going when the app is in the background; iPhones
 * before iOS 17.1 can't run mpegts.js at all. Multiview tiles (compact) stay
 * on mpegts.js, which needs no extra connection per tile.
 */
export function prefersNativeHls(env: { ios: boolean; canPlayHls: boolean }, compact: boolean): boolean {
  return env.ios && env.canPlayHls && !compact;
}

/** sameOriginPath keeps only the path of a cast URL, so the phone fetches
 * it from the address it already uses (RISKWATCH_CAST_URL may name a LAN
 * address that a phone away from home can't reach). */
export function sameOriginPath(url: string): string {
  try {
    const u = new URL(url);
    return u.pathname + u.search;
  } catch {
    return url;
  }
}
