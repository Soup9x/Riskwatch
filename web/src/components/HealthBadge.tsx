import type { HealthSummary, StreamCheck, StreamQuality } from "../api/types";
import { checkDetail, checkLabel, checkTone } from "../lib/checks";
import { healthDetail, healthLabel, healthTone } from "../lib/health";
import { qualityDetail, qualityLabel, qualityTone } from "../lib/quality";
import { Badge } from "./ui";

/** HealthBadge shows a stream's reliability score (or "new"). */
export function HealthBadge({ score }: { score: HealthSummary | null | undefined }) {
  return (
    <Badge tone={healthTone(score)} title={`Reliability ${healthLabel(score)}: ${healthDetail(score)}`}>
      {healthLabel(score)}
    </Badge>
  );
}

/** CheckBadge shows a stream's wrong-game (caption) check; nothing when it was never checked. */
export function CheckBadge({ check }: { check: StreamCheck | null | undefined }) {
  if (!check) return null;
  return (
    <Badge tone={checkTone(check)} title={checkDetail(check)}>
      {checkLabel(check)}
    </Badge>
  );
}

/** QualityBadge shows a stream's measured picture ("1080p60"); nothing until it was measured. */
export function QualityBadge({ quality }: { quality: StreamQuality | null | undefined }) {
  const label = qualityLabel(quality);
  if (!label) return null;
  return (
    <Badge tone={qualityTone(quality)} title={`Picture: ${qualityDetail(quality)}`}>
      {label}
    </Badge>
  );
}
