import { useState, type ReactNode } from "react";
import { CopyButton } from "@/components/ui/copy-button";
import { cn } from "@/lib/cn";

export interface CodeTab {
  label: string;
  code: string;
}

/**
 * A code card: tabs for the variants (npm · yarn · pnpm, Claude · Codex, a file name), a label row, numbered lines and a
 * copy button that copies the tab being shown.
 */
export function CodeTabs({ tabs, title, label = "Code" }: { tabs: CodeTab[]; title?: ReactNode; label?: string }) {
  const [at, setAt] = useState(0);
  const tab = tabs[Math.min(at, tabs.length - 1)];
  if (!tab) return null;
  return (
    <div aria-label={label} role="group" className="overflow-hidden rounded-md bg-surface shadow-card">
      <div className="flex h-10 items-center justify-between border-b border-line px-3">
        {title ? <span className="flex items-center gap-2 text-[13px] text-muted">{title}</span> : <span />}
        <div className="flex items-center gap-1">
          {tabs.length > 1 && (
            <div role="tablist" aria-label={`${label} variants`} className="flex gap-1">
              {tabs.map((t, i) => (
                <button key={t.label} role="tab" aria-selected={i === at} onClick={() => setAt(i)} className={cn("h-7 rounded-md px-2.5 text-[13px]", i === at ? "bg-active font-medium" : "text-muted hover:text-fg")}>{t.label}</button>
              ))}
            </div>
          )}
          <CopyButton value={tab.code} label="Copy code" />
        </div>
      </div>
      <pre className="overflow-x-auto px-3 py-3 font-mono text-[13px] leading-6">
        {tab.code.split("\n").map((line, i) => (
          <div key={i} className="flex gap-4">
            <span aria-hidden className="w-4 shrink-0 select-none text-right text-faint">{i + 1}</span>
            <code className="whitespace-pre">{line || " "}</code>
          </div>
        ))}
      </pre>
    </div>
  );
}
