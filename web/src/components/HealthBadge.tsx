import type { HealthSummary } from "../api/types";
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
