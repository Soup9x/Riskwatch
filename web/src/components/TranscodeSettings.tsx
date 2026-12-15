import { useState } from "react";
import { useTranscode, useUpdateTranscode } from "../api/queries";
import { Badge, Button, ErrorText, Field, Input, Select } from "./ui";

/** TranscodeSettings shows FFmpeg's status and the transcoding settings. */
export function TranscodeSettings() {
  const tc = useTranscode();
  const save = useUpdateTranscode();
  const [maxSessions, setMaxSessions] = useState<string | null>(null);
  if (tc.isPending) return <p className="text-muted">Loading…</p>;
  if (tc.isError) return <ErrorText error={tc.error} />;
  const d = tc.data;
  const available = d.presets.filter((p) => p.available);

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        {d.ffmpeg.available ? (
          <>
            <Badge tone="ok">FFmpeg ready</Badge>
            <span className="font-mono text-xs text-muted">{d.ffmpeg.version}</span>
            <span className="text-xs text-muted">· {d.active} converting now</span>
          </>
        ) : (
          <>
            <Badge>Not available</Badge>
            <span className="text-xs text-muted">{d.ffmpeg.problem}</span>
          </>
        )}
      </div>

      <ul className="grid gap-2 md:grid-cols-2">
        {d.presets.map((p) => (
          <li key={p.name} className={`rounded-md border border-border px-3 py-2 ${p.available ? "" : "opacity-60"}`}>
            <div className="flex items-center gap-2">
              <span className="font-medium">{p.label}</span>
              <code className="text-[11px] text-muted">{p.name}</code>
              {p.heavy && <Badge tone="warn">heavy CPU</Badge>}
              {!p.available && d.ffmpeg.available && <Badge>needs {p.needs.join(", ")}</Badge>}
            </div>
            <p className="mt-1 text-xs text-muted">{p.description}</p>
          </li>
        ))}
      </ul>

      <div className="grid gap-3 md:grid-cols-2">
        <Field
          label="Default for apps"
          hint="Used by M3U, Xtream and HDHomeRun clients when their URL names no preset. Add ?preset=<name> (or ?preset=original) to a playlist URL to choose per app."
        >
          <Select
            value={d.default_preset}
            disabled={!d.ffmpeg.available || save.isPending}
            onChange={(e) => save.mutate({ default_preset: e.target.value })}
          >
            <option value="">Original (no conversion)</option>
            {available.map((p) => (
              <option key={p.name} value={p.name}>
                {p.label}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="Max channels converting at once" hint="Each heavy preset takes about one CPU core. 0 means no limit. Viewers of the same channel and preset share one conversion.">
          <div className="flex gap-2">
            <Input
              type="number"
              min={0}
              max={64}
              value={maxSessions ?? String(d.max_sessions)}
              onChange={(e) => setMaxSessions(e.target.value)}
            />
            <Button
              disabled={maxSessions === null || save.isPending}
              onClick={() => save.mutate({ max_sessions: Number(maxSessions) || 0 }, { onSuccess: () => setMaxSessions(null) })}
            >
              Save
            </Button>
          </div>
        </Field>
      </div>
      <ErrorText error={save.error} />
    </div>
  );
}
