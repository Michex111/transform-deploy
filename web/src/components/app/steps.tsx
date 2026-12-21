import type { ReactNode } from "react";

/** Numbered steps joined by a vertical rail: a circled number, a title, then the step's content (usually a CodeTabs). */
export function Steps({ steps }: { steps: { title: string; description?: ReactNode; children?: ReactNode }[] }) {
  return (
    <ol className="relative">
      {steps.map((s, i) => (
        <li key={s.title} className="relative flex gap-4 pb-8 last:pb-0">
          {i < steps.length - 1 && <span aria-hidden className="absolute bottom-0 left-[13px] top-8 w-px bg-line" />}
          <span aria-hidden className="relative z-10 flex size-7 shrink-0 items-center justify-center rounded-full bg-bg text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)]">{i + 1}</span>
          <div className="min-w-0 flex-1">
            <h4 className="font-semibold">{s.title}</h4>
            {s.description && <p className="mt-1 text-muted">{s.description}</p>}
            {s.children && <div className="mt-3">{s.children}</div>}
          </div>
        </li>
      ))}
    </ol>
  );
}
