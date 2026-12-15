/** playLinks builds a user's links for playing one channel. The stream URL
 * template comes from /me/outputs (stream_url_template). */
export function playLinks(streamTemplate: string, channelId: number): { stream: string; playlist: string } {
  const stream = streamTemplate.replace("{channel_id}", String(channelId));
  // .../o/<token>/stream/<id>.ts -> .../o/<token>/channel/<id>.m3u
  const playlist = stream.replace(/\/stream\/(\d+)\.ts$/, "/channel/$1.m3u");
  return { stream, playlist };
}
