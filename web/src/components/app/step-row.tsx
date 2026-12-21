import { ChevronRight } from "lucide-react";
import { Collapsible } from "radix-ui";
import type { ReactNode } from "react";

/** One collapsible step of a deployment: chevron + title on the left; chips, duration and a status icon on the right. */
export function StepRow({ title, right, defaultOpen, children, last }: { title: string; right?: ReactNode; defaultOpen?: boolean; children?: ReactNode; last?: boolean }) {
  return (
    <Collapsible.Root defaultOpen={defaultOpen} className={last ? "" : "border-b border-line"}>
      <Collapsible.Trigger className="group flex h-14 w-full items-center gap-3 px-4 text-left outline-offset-[-2px] hover:bg-hover/50">
        <ChevronRight className="size-4 text-muted transition-transform group-data-[state=open]:rotate-90" strokeWidth={1.5} aria-hidden />
        <span className="font-medium tracking-[var(--tracking-ui)]">{title}</span>
        <span className="ml-auto flex items-center gap-3 text-muted">{right}</span>
      </Collapsible.Trigger>
      {children && <Collapsible.Content className="border-t border-line">{children}</Collapsible.Content>}
    </Collapsible.Root>
  );
}
