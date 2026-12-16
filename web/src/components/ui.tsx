import { useEffect, useRef, useState, type ButtonHTMLAttributes, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes } from "react";
import { logoSrc } from "../lib/logo";
import { highlightParts } from "../lib/order";

type Variant = "primary" | "default" | "danger" | "ghost";

const variants: Record<Variant, string> = {
  primary: "bg-accent text-white hover:bg-accent-hover border-transparent shadow-sm shadow-accent/20",
  default: "bg-panel-hover text-fg hover:bg-border border-border",
  danger: "bg-transparent text-accent-fg hover:bg-live/10 border-live/40",
  ghost: "bg-transparent text-muted hover:text-fg hover:bg-panel-hover border-transparent",
};

export function Button({
  variant = "default",
  className = "",
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant }) {
  return (
    <button
      type="button"
      {...props}
      className={`inline-flex items-center justify-center gap-1.5 rounded-lg border px-3 py-1.5 text-sm font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${variants[variant]} ${className}`}
    />
  );
}

const fieldClass =
  "rounded-lg border border-border bg-field px-3 py-1.5 text-sm text-fg placeholder:text-muted/70 transition-colors hover:border-[#33333a] focus:border-accent-fg/60 focus:outline-none";

export function Input({ className = "", ...props }: InputHTMLAttributes<HTMLInputElement>) {
  return <input {...props} className={`${fieldClass} ${className}`} />;
}

export function Select({ className = "", ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select {...props} className={`${fieldClass} pr-2 ${className}`} />;
}

export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1.5 text-sm">
      <span className="text-[13px] font-semibold text-fg/90">{label}</span>
      {children}
      {hint && <span className="text-xs text-muted">{hint}</span>}
    </label>
  );
}

export function Checkbox({ label, checked, onChange }: { label: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className="flex items-center gap-2 text-sm">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} className="h-4 w-4 accent-accent" />
      {label}
    </label>
  );
}

const badgeTones = {
  ok: "bg-ok/15 text-ok",
  warn: "bg-warn/15 text-warn",
  bad: "bg-live/15 text-accent-fg",
  muted: "bg-panel-hover text-muted",
};

export function Badge({ tone = "muted", children, title }: { tone?: keyof typeof badgeTones; children: ReactNode; title?: string }) {
  return (
    <span title={title} className={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${badgeTones[tone]}`}>
      {children}
    </span>
  );
}

/** LiveBadge is the red pill for things that are on air now. */
export function LiveBadge({ label = "LIVE" }: { label?: string }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-accent-soft px-2 py-0.5 text-[10px] font-bold tracking-wide text-accent-fg ring-1 ring-accent-line">
      <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-live" />
      {label}
    </span>
  );
}

export function ErrorText({ error }: { error: unknown }) {
  if (!error) return null;
  const msg = error instanceof Error ? error.message : String(error);
  return <p className="rounded-lg border border-live/30 bg-live/10 px-3 py-2 text-sm text-accent-fg">{msg}</p>;
}

export function Card({ title, actions, children, className = "" }: { title?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={`rounded-2xl border border-border bg-panel ${className}`}>
      {(title || actions) && (
        <div className="flex items-center justify-between gap-2 border-b border-border px-5 py-3">
          <h2 className="text-sm font-semibold text-strong">{title}</h2>
          <div className="flex items-center gap-2">{actions}</div>
        </div>
      )}
      <div className="p-5">{children}</div>
    </div>
  );
}

/**
 * Modal is a centred window over the page for forms, editors and details, so
 * nothing opens at the far edge of a wide screen. Escape or the backdrop
 * closes it.
 */
export function Modal({ title, onClose, children, wide }: { title: ReactNode; onClose: () => void; children: ReactNode; wide?: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  const closeRef = useRef(onClose);
  useEffect(() => {
    closeRef.current = onClose;
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // Only the top-most window closes on Escape.
      const all = document.querySelectorAll("[data-rw-modal]");
      if (e.key === "Escape" && all[all.length - 1] === ref.current) closeRef.current();
    };
    window.addEventListener("keydown", onKey);
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    ref.current?.focus();
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prev;
    };
  }, []);
  return (
    <div className="fixed inset-0 z-40 flex items-center justify-center bg-black/70 p-4 backdrop-blur-[2px] sm:p-8" onMouseDown={onClose}>
      <div
        ref={ref}
        data-rw-modal
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        className={`rw-pop flex max-h-[90vh] w-full ${wide ? "max-w-5xl" : "max-w-2xl"} flex-col overflow-hidden rounded-2xl border border-[#2a2a30] bg-panel shadow-2xl shadow-black/80 focus:outline-none`}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between gap-3 border-b border-border px-6 py-4">
          <h2 className="truncate font-display text-lg font-bold text-strong">{title}</h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="rounded-lg border border-border bg-field p-1.5 text-muted transition-colors hover:border-accent-line hover:text-strong"
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" aria-hidden="true">
              <path d="M6 6l12 12M18 6L6 18" />
            </svg>
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5">{children}</div>
      </div>
    </div>
  );
}

/** Drawer is the old name of Modal, kept so older pages still build. */
export const Drawer = Modal;

export function Empty({ children }: { children: ReactNode }) {
  return <p className="py-10 text-center text-sm text-muted">{children}</p>;
}

/** Highlight marks the words of query inside text. */
export function Highlight({ text, query }: { text: string; query: string }) {
  return (
    <>
      {highlightParts(text, query).map((p, i) =>
        p.hit ? (
          <mark key={i} className="rounded-sm bg-accent/35 text-strong">
            {p.text}
          </mark>
        ) : (
          <span key={i}>{p.text}</span>
        ),
      )}
    </>
  );
}

export function Logo({ src: raw, name }: { src: string; name: string }) {
  const src = logoSrc(raw);
  if (!src) {
    return (
      <span className="flex h-7 w-10 shrink-0 items-center justify-center rounded-md bg-panel-hover text-[10px] font-bold text-fg/80">
        {name.slice(0, 3).toUpperCase()}
      </span>
    );
  }
  return (
    <img
      src={src}
      alt=""
      loading="lazy"
      referrerPolicy="no-referrer"
      // A light halo keeps dark logos (dark purple, navy, black) visible on
      // the black theme without washing out white ones.
      className="h-7 w-10 shrink-0 rounded-md bg-[#3a3a42] object-contain p-0.5 [filter:drop-shadow(0_0_1px_rgba(255,255,255,0.9))_drop-shadow(0_0_3px_rgba(255,255,255,0.35))]"
      onError={(e) => (e.currentTarget.style.visibility = "hidden")}
    />
  );
}

export function PageHeader({ title, subtitle, actions }: { title: string; subtitle?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-3">
      <div>
        <h1 className="font-display text-[28px] font-bold leading-tight tracking-tight text-strong">{title}</h1>
        {subtitle && <p className="mt-0.5 text-sm text-muted">{subtitle}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

/** CopyField shows a read-only value with a Copy button. */
export function CopyField({ label, value, hint }: { label: string; value: string; hint?: ReactNode }) {
  const [copied, setCopied] = useState(false);
  const ref = useRef<HTMLInputElement>(null);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      // The clipboard API needs HTTPS; fall back to selecting the text.
      ref.current?.select();
    }
  };
  return (
    <Field label={label} hint={hint}>
      <div className="flex gap-2">
        <input
          ref={ref}
          readOnly
          value={value}
          onFocus={(e) => e.currentTarget.select()}
          className="min-w-0 flex-1 rounded-lg border border-border bg-field px-3 py-1.5 font-mono text-xs text-fg focus:border-accent-fg/60 focus:outline-none"
        />
        <Button onClick={() => void copy()}>{copied ? "Copied" : "Copy"}</Button>
      </div>
    </Field>
  );
}

/** Toggle is a small segmented control. */
export function Toggle<T>({ options, value, onChange }: { options: { v: T; label: string }[]; value: T; onChange: (v: T) => void }) {
  return (
    <div className="inline-flex rounded-full border border-border bg-field p-0.5" role="group">
      {options.map((o) => (
        <button
          key={o.label}
          type="button"
          aria-pressed={o.v === value}
          onClick={() => onChange(o.v)}
          className={`rounded-full px-3 py-1 text-sm font-medium transition-colors ${
            o.v === value ? "bg-raised text-strong shadow-sm shadow-black/40" : "text-muted hover:text-fg"
          }`}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** Chip is a pill-shaped filter toggle (league chips, state filters). */
export function Chip({ on, onClick, title, children }: { on: boolean; onClick: () => void; title?: string; children: ReactNode }) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={on}
      title={title}
      className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-sm font-medium transition-colors ${
        on ? "border-raised-line bg-raised text-strong" : "border-border text-fg hover:border-raised-line"
      }`}
    >
      {children}
    </button>
  );
}

/** SectionToggle is the header of a collapsible section: chevron, label, count and extras. */
export function SectionToggle({
  open,
  onToggle,
  label,
  count,
  children,
  actions,
}: {
  open: boolean;
  onToggle: () => void;
  label: ReactNode;
  count?: number;
  children?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={open}
        className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-1 py-1 text-left text-sm font-medium text-strong hover:bg-panel-hover"
      >
        <span className={`inline-block w-3 shrink-0 text-muted transition-transform ${open ? "rotate-90" : ""}`}>›</span>
        <span className="truncate">{label}</span>
        {count !== undefined && <span className="text-xs font-normal tabular-nums text-muted">{count}</span>}
        {children}
      </button>
      {actions && <div className="flex flex-wrap items-center gap-1.5">{actions}</div>}
    </div>
  );
}

/**
 * Popover is a small menu anchored under its button (page settings, not
 * editors: those open in a Modal). Escape or a click outside closes it.
 */
export function Popover({ label, icon, children }: { label: string; icon: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [open]);
  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-label={label}
        title={label}
        className={`inline-flex h-8 w-8 items-center justify-center rounded-full border transition-colors ${
          open ? "border-raised-line bg-raised text-strong" : "border-border text-muted hover:border-raised-line hover:text-fg"
        }`}
      >
        {icon}
      </button>
      {open && (
        <div
          role="dialog"
          aria-label={label}
          className="rw-pop fixed inset-x-4 z-30 mt-2 rounded-2xl sm:absolute sm:inset-x-auto sm:right-0 sm:top-full sm:w-72 border border-[#2a2a30] bg-panel p-4 shadow-2xl shadow-black/70"
        >
          {children}
        </div>
      )}
    </div>
  );
}
