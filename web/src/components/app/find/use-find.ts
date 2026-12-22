import { useParams, useRouter, useRouterState } from "@tanstack/react-router";
import { useEffect, useMemo, useState } from "react";
import { useMe, useProjects, useServiceEnvs } from "@/api/hooks";
import type { CommandEntry } from "@/components/ui/command";
import { useRole } from "@/lib/roles";
import { setThemeMode } from "@/lib/theme";
import { findEntries, type FindCtx } from "./entries";
import { recentPages } from "./recent";

/** The entries of the Find menu for the page being shown. */
export function useFind(open: boolean, toggleSidebar: () => void): CommandEntry[] {
  const params = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const path = useRouterState({ select: (s) => s.location.pathname });
  const router = useRouter();
  const me = useMe().data;
  const org = params.org ?? (me?.orgs.find((m) => m.org.slug === me.default_org) ?? me?.orgs[0])?.org.slug;
  const projects = useProjects(org ?? "").data;
  const envs = useServiceEnvs(org ?? "", params.projectId ?? "").data;
  const role = useRole(org);
  const [docs, setDocs] = useState<FindCtx["docs"]>([]);

  // The docs carry their text with them, so they are loaded only once the menu is used.
  useEffect(() => {
    if (!open || docs.length) return;
    void import("@/features/docs/content").then(({ DOCS, GROUPS, docHref }) =>
      setDocs(DOCS.map((d) => ({ slug: d.slug, title: d.title, href: docHref(d), group: GROUPS.find((g) => g.id === d.group)?.title ?? "" }))),
    );
  }, [open, docs.length]);

  return useMemo(() => {
    if (!open) return [];
    const dark = document.documentElement.classList.contains("dark");
    return findEntries({
      org, projectId: params.projectId, se: params.se, path, role, me, docs, dark,
      projects: projects ?? [], envs: envs ?? [], recent: recentPages(),
      go: (href) => router.history.push(href),
      toggleTheme: () => setThemeMode(dark ? "light" : "dark"),
      toggleSidebar,
    });
  }, [open, org, params.projectId, params.se, path, role, me, docs, projects, envs, router, toggleSidebar]);
}
