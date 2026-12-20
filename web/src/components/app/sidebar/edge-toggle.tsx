import { ChevronLeft } from "lucide-react";

/**
 * Vercel's collapse button: a 24px circle on the sidebar's right border, halfway down the window. It is invisible until
 * the pointer is over the sidebar (or the button has focus), then fades in after 150ms.
 */
export function EdgeToggle({ onClick }: { onClick: () => void }) {
  return (
    <button
      type="button"
      aria-label="Toggle sidebar"
      onClick={onClick}
      className="absolute right-0 top-1/2 z-30 flex size-6 translate-x-1/2 -translate-y-1/2 cursor-pointer items-center justify-center rounded-full border border-[var(--ds-alpha-400)] bg-bg text-muted opacity-0 outline-none transition-opacity delay-150 duration-150 hover:text-fg focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-blue group-hover/sidebar:opacity-100 hover:opacity-100 motion-reduce:transition-none"
    >
      <ChevronLeft className="size-4" strokeWidth={1.5} />
    </button>
  );
}
