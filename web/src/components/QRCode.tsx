import { useEffect, useState } from "react";

type Matrix = boolean[][];

/** QRCode draws text as a QR code (black on white, for phone cameras). The
 * encoder is loaded on demand so it stays out of the main bundle. */
export default function QRCode({ text, size = 200 }: { text: string; size?: number }) {
  const [m, setM] = useState<{ text: string; matrix: Matrix } | null>(null);
  useEffect(() => {
    let live = true;
    void import("qrcode-generator").then(({ default: qrcode }) => {
      const qr = qrcode(0, "M");
      qr.addData(text);
      qr.make();
      const n = qr.getModuleCount();
      const matrix = Array.from({ length: n }, (_, r) => Array.from({ length: n }, (_, c) => qr.isDark(r, c)));
      if (live) setM({ text, matrix });
    });
    return () => {
      live = false;
    };
  }, [text]);
  const matrix = m?.text === text ? m.matrix : null;
  if (!matrix) return <div style={{ width: size, height: size }} className="animate-pulse rounded-lg bg-white/80" />;
  const n = matrix.length;
  const quiet = 4;
  const dim = n + quiet * 2;
  let path = "";
  matrix.forEach((row, r) =>
    row.forEach((dark, c) => {
      if (dark) path += `M${c + quiet} ${r + quiet}h1v1h-1z`;
    }),
  );
  return (
    <svg width={size} height={size} viewBox={`0 0 ${dim} ${dim}`} shapeRendering="crispEdges" role="img" aria-label="QR code" className="rounded-lg">
      <rect width={dim} height={dim} fill="#fff" />
      <path d={path} fill="#000" />
    </svg>
  );
}
