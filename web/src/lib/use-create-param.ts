import { useSearch } from "@tanstack/react-router";
import { useEffect } from "react";
import { useSetSearch } from "@/lib/search";

/** Opens a page's create form when the address asks for it (Create New in the top bar), then tidies the address. */
export function useCreateParam(open: () => void, allowed: boolean) {
  const { create } = useSearch({ strict: false }) as { create?: string | number };
  const set = useSetSearch();
  useEffect(() => {
    if (!create || !allowed) return;
    open();
    set({ create: undefined });
  });
}
