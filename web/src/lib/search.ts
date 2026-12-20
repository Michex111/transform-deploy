import { useRouter } from "@tanstack/react-router";

/** `"a,b"` ⇄ `["a","b"]` for list-valued search params. */
export const csv = (s?: string): string[] => (s ? s.split(",").filter(Boolean) : []);
export const toCsv = (a: string[]): string | undefined => (a.length ? a.join(",") : undefined);

/**
 * Update search params of the page being shown, from anywhere (the sidebar panel uses it). Keeps the other params,
 * drops the ones set to undefined, and replaces the history entry so filter clicks do not fill the back button.
 */
export function useSetSearch() {
  const router = useRouter();
  return (patch: Record<string, string | number | undefined>) => {
    void router.navigate({
      to: router.state.location.pathname,
      search: (prev: Record<string, unknown>) => {
        const next = { ...prev, ...patch };
        for (const k of Object.keys(next)) if (next[k] === undefined) delete next[k];
        return next;
      },
      replace: true,
    } as never);
  };
}
