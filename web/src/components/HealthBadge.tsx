import type { HealthSummary, StreamCheck } from "../api/types";
import { checkDetail, checkLabel, checkTone } from "../lib/checks";
import { healthDetail, healthLabel, healthTone } from "../lib/health";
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
