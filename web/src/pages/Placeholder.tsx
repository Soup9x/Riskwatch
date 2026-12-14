type Props = { title: string; text: string; milestone?: string };

export default function Placeholder({ title, text, milestone }: Props) {
  return (
    <section>
      <h1 className="text-xl font-semibold">{title}</h1>
      <div className="mt-4 rounded-lg border border-dashed border-border bg-panel p-6 text-sm text-muted">
        <p>{text}</p>
        {milestone && <p className="mt-2 text-xs uppercase tracking-wide">Coming in {milestone}</p>}
      </div>
    </section>
  );
}
