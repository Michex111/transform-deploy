import type { ReactNode } from "react";
import { NavLink } from "@/components/app/nav-link";
import { cn } from "@/lib/cn";
import { onArrowKeys } from "@/lib/roving";

export interface TabLink {
  label: string;
  href: string;
  exact?: boolean;
}

/** The deployment-style strip: 32px pills, the active one filled. Each tab is a real link. */
export function PillTabs({ tabs, label }: { tabs: TabLink[]; label: string }) {
  return (
    <nav aria-label={label} className="flex gap-1">
      {tabs.map((t) => (
        <NavLink key={t.href} href={t.href} exact={t.exact} className="inline-flex h-8 items-center rounded-md px-3 text-muted tracking-[var(--tracking-ui)] hover:bg-hover hover:text-fg data-[active]:bg-active data-[active]:font-medium data-[active]:text-fg">
          {t.label}
        </NavLink>
      ))}
    </nav>
  );
}

/** Underline tabs for settings-style pages: state-driven, with a foreground-colored underline under the active tab. */
export function UnderlineTabs<T extends string>({ value, onChange, tabs, label }: { value: T; onChange: (v: T) => void; tabs: { value: T; label: ReactNode }[]; label: string }) {
  return (
    <div role="tablist" aria-label={label} onKeyDown={onArrowKeys} className="flex min-w-0 max-w-full gap-5 overflow-x-auto border-b border-line">
      {tabs.map((t) => (
        <button
          key={t.value}
          role="tab"
          aria-selected={t.value === value}
          tabIndex={t.value === value ? 0 : -1}
          onClick={() => onChange(t.value)}
          className={cn("-mb-px h-11 border-b-2 px-0.5 tracking-[var(--tracking-ui)]", t.value === value ? "border-fg font-medium text-fg" : "border-transparent text-muted hover:text-fg")}
        >
          {t.label}
        </button>
      ))}
    </div>
  );
}
