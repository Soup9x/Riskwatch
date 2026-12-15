/** Helpers for the built-in browser player (pure, so they are unit-tested). */

/** watchURL is the absolute URL of a channel's browser stream. It must be
 * absolute because the player fetches from a worker. */
export function watchURL(channelId: number, base: string): string {
  return new URL(`/api/v1/channels/${channelId}/watch`, base).href;
}

/** streamWatchURL is the browser stream of one feed of an event. */
export function streamWatchURL(streamId: number, base: string): string {
  return new URL(`/api/v1/streams/${streamId}/watch`, base).href;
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
