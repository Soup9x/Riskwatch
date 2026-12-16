// Images (channel logos, guide icons, team logos) are loaded through the
// server's /logo route, so the browser never contacts the image's original
// host, which is often the IPTV provider.
export function logoSrc(raw: string): string {
  const url = raw.trim();
  if (/^https?:\/\//i.test(url)) return `/api/v1/logo?url=${encodeURIComponent(url)}`;
  if (/^data:image\//i.test(url)) return url;
  return "";
}
