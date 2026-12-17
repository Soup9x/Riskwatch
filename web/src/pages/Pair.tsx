import { useState, type FormEvent } from "react";
import { useSearchParams } from "react-router";
import { useApproveTV } from "../api/queries";
import { Button, Card, ErrorText, Input, PageHeader } from "../components/ui";

/** formatCode shows a typed code as XXXX-XXXX while keeping what was typed. */
function formatCode(raw: string): string {
  const s = raw.toUpperCase().replace(/[^A-Z0-9]/g, "").slice(0, 8);
  return s.length > 4 ? `${s.slice(0, 4)}-${s.slice(4)}` : s;
}

/** PairTVCard approves the code a Riskwatch TV app shows. */
export function PairTVCard({ initialCode = "" }: { initialCode?: string }) {
  const approve = useApproveTV();
  const [code, setCode] = useState(formatCode(initialCode));
  const ready = code.replace("-", "").length === 8;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    approve.mutate(code, { onSuccess: () => setCode("") });
  };
  return (
    <Card title="TV apps">
      <p className="mb-3 text-sm text-muted">
        Open Riskwatch on your Roku, Google TV or Fire TV, enter this server's address, and type the code the TV shows here. The TV
        signs in as you, without your password. It is listed under API keys as <span className="text-fg">TV: …</span>, where you can
        revoke it.
      </p>
      <form onSubmit={submit} className="flex gap-2">
        <Input
          aria-label="Code shown on the TV"
          placeholder="XXXX-XXXX"
          value={code}
          onChange={(e) => setCode(formatCode(e.target.value))}
          className="w-40 font-mono text-lg tracking-widest uppercase"
          autoComplete="off"
          spellCheck={false}
        />
        <Button type="submit" variant="primary" disabled={!ready || approve.isPending}>
          Pair TV
        </Button>
      </form>
      <ErrorText error={approve.error} />
      {approve.data && (
        <p className="mt-3 text-sm text-strong">
          Paired <span className="font-medium">{approve.data.device_name}</span>. It will sign in within a few seconds.
        </p>
      )}
    </Card>
  );
}

/** PairPage is where a TV's QR code and on-screen link lead (/pair?code=…). */
export default function PairPage() {
  const [params] = useSearchParams();
  return (
    <section className="flex max-w-3xl flex-col gap-4">
      <PageHeader title="Pair a TV" subtitle="Sign a Riskwatch TV app in to your account." />
      <PairTVCard initialCode={params.get("code") ?? ""} />
    </section>
  );
}
