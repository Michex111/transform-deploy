import { useParams, useSearch } from "@tanstack/react-router";
import { useTraces } from "@/api/traces";
import { useUrlRange } from "@/components/app/time-range";
import { csv, useSetSearch } from "@/lib/search";
import { FILTER_KEYS, emptyFilters, type FilterKey, type ListMode, type TraceFilters } from "@/lib/traces";

/**
 * Everything the Traces page shows is in the URL (`?list=traces&status=error&service=postgres&q=checkout&range=6h`), so the
 * page and the sidebar panel read the same thing and a link shares it. Both call this and share one request.
 */
export function useTraceView() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const range = useUrlRange("1h");
  const list: ListMode = search.list === "traces" ? "traces" : "spans";
  const filters: TraceFilters = emptyFilters();
  for (const k of FILTER_KEYS) filters[k] = csv(search[k] === undefined ? "" : String(search[k]));
  filters.q = search.q === undefined ? "" : String(search.q);
  const live = String(search.live) === "1";
  const query = useTraces({ org, se, list, range, filters, live });
  const toggle = (k: FilterKey, v: string) => set({ [k]: filters[k].includes(v) ? filters[k].filter((x) => x !== v).join(",") || undefined : [...filters[k], v].join(",") });
  const reset = () => set({ ...Object.fromEntries(FILTER_KEYS.map((k) => [k, undefined])), q: undefined, range: undefined, since: undefined, until: undefined });
  return { org, projectId, se, search, set, range, list, filters, live, query, toggle, reset, trace: typeof search.trace === "string" ? search.trace : undefined };
}
