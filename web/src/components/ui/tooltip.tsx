import { Tooltip as T } from "radix-ui";
import type { ReactNode } from "react";

/** A light pill that appears on hover or focus; wrap an interactive element (it is passed `asChild`). */
export function Tooltip({ content, children, side = "top" }: { content: ReactNode; children: ReactNode; side?: "top" | "right" | "bottom" | "left" }) {
  return (
    <T.Provider delayDuration={300}>
      <T.Root>
        <T.Trigger asChild>{children}</T.Trigger>
        <T.Portal>
          <T.Content side={side} sideOffset={6} className="td-tip z-[60] rounded-md bg-fg px-2.5 py-1.5 text-xs font-medium text-bg shadow-popover">
            {content}
          </T.Content>
        </T.Portal>
      </T.Root>
    </T.Provider>
  );
}
