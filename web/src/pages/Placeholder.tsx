import { EyeLogo } from "../components/icons";

type Props = { title: string; text: string; milestone?: string };

export default function Placeholder({ title, text, milestone }: Props) {
  return (
    <section>
      <h1 className="font-display text-[28px] font-bold tracking-tight text-strong">{title}</h1>
      <div className="mt-6 flex flex-col items-center gap-3 rounded-2xl border border-border bg-panel px-6 py-14 text-center">
        <span className="flex h-12 w-12 items-center justify-center rounded-2xl bg-accent-soft text-accent-fg ring-1 ring-accent-line">
          <EyeLogo size={22} />
        </span>
        <p className="max-w-md text-sm text-fg">{text}</p>
        {milestone && <p className="text-xs font-semibold tracking-wide text-muted uppercase">Coming in {milestone}</p>}
      </div>
    </section>
  );
}
