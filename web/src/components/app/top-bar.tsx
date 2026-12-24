import { useMatches, useParams, useRouter, useRouterState } from "@tanstack/react-router";
import { Box, Boxes, Database, FolderGit2, Globe, KeyRound, Menu, PanelLeft, Plus, Rocket, UserPlus } from "lucide-react";
import { lazy, Suspense, useEffect, useState } from "react";
import { useProjects, useServiceEnvs } from "@/api/hooks";
import { Button } from "@/components/ui/button";
import { Menu as DropMenu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";
import { crumbHrefs } from "@/lib/crumbs";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { hasPage } from "@/lib/service-type";
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import type { CreateKind } from "@/features/create/create-sheets";
import { Wordmark } from "./logo";
import { NavLink } from "./nav-link";
import { ScopeSwitcher } from "./scope-switcher";

const CreateSheets = lazy(() => import("@/features/create/create-sheets").then((m) => ({ default: m.CreateSheets })));

/** A deployment's id is a UUID: its first block names it well enough in a path (the full one is in the tooltip and on the page). */
const shortId = (id: string) => (id.length > 12 ? id.slice(0, 8) : id);

/**
 * The 56px bar: sidebar toggle, then the scope breadcrumb (project / service switchers, each with a clear button that goes
 * one level up), and the page title in the middle. Deep pages show a breadcrumb in place of the title.
 */
export function TopBar({ collapsed, onShow, onOpenMobile }: { collapsed: boolean; onShow: () => void; onOpenMobile: () => void }) {
  const { org, projectId, se, deploymentId } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; deploymentId?: string };
  const router = useRouter();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const staticData = useMatches({ select: (ms) => ms[ms.length - 1]?.staticData });
  const projects = useProjects(org ?? "").data ?? [];
  const envs = useServiceEnvs(org ?? "", projectId ?? "").data ?? [];
  const role = useRole(org);
  const [creating, setCreating] = useState<CreateKind>();
  const project = projects.find((p) => p.id === projectId);
  const env = envs.find((e) => e.id === se);
  // A deleted service is not in the list any more, but its settings page still is (to restore it).
  const gone = useServiceEnvs(org ?? "", se && envs.length && !env ? (projectId ?? "") : "", true).data?.find((e) => e.id === se);
  const go = (href: string) => router.history.push(href);
  const title = staticData?.title;
  useEffect(() => {
    document.title = title ? `${title} · Transform` : "Transform";
  }, [title]);

  // Switching service keeps the section (logs stays logs), if the other service has it; a deployment page goes back to its list.
  const switchService = (id: string) => {
    const sub = (pathname.split(/\/s\/[^/]+\/?/)[1] ?? "").replace(/^deployments\/.*$/, "deployments");
    const there = paths.service(org!, projectId!, id);
    go(sub && hasPage(envs.find((e) => e.id === id)?.service_type, sub) ? `${there}/${sub}` : there);
  };

  const deep = staticData?.crumb === "deployment" || Array.isArray(staticData?.crumb);
  const sep = (cls = "hidden @2xl:inline") => <span aria-hidden className={cn("shrink-0 text-faint", cls)}>/</span>;

  // Three parts side by side, never on top of each other: the path, the title, the button. The outer two share the space
  // equally, which centers the title; a path too long for its half pushes the title over instead of running under it. In a
  // narrow bar (measured on the bar, not the window: the sidebar may be open) the title gives way first, then the project.
  return (
    <header className="@container h-14 shrink-0 border-b border-line">
      <div className="flex h-full items-center gap-3 px-4">
      <div className={cn("flex min-w-0 flex-1 items-center gap-2", !deep && (se ? "@4xl:min-w-fit" : "@2xl:min-w-fit"))}>
      {collapsed && (
        <Tooltip content="Open sidebar">
          <Button variant="ghost" size="icon" aria-label="Open sidebar" onClick={onShow} className="hidden shrink-0 md:inline-flex">
            <PanelLeft strokeWidth={1.5} />
          </Button>
        </Tooltip>
      )}
      <Button variant="ghost" size="icon" aria-label="Open navigation" onClick={onOpenMobile} className="shrink-0 md:hidden"><Menu strokeWidth={1.5} /></Button>
      {!projectId && <span className="hidden sm:inline md:hidden"><Wordmark /></span>}
      {org && projectId && (
        <>
          {collapsed && <span className="hidden h-5 w-px shrink-0 bg-line md:block" />}
          <div className={cn("min-w-0", se && "hidden @2xl:block")}>
          <ScopeSwitcher
            icon={<FolderGit2 strokeWidth={1.5} />}
            label={project ? project.display_name || project.full_name : "Project"}
            placeholder="Find project…"
            items={projects.map((p) => ({ id: p.id, label: p.display_name || p.full_name }))}
            currentId={projectId}
            onSelect={(id) => go(paths.project(org, id))}
            onClear={() => go(paths.org(org))}
          />
          </div>
        </>
      )}
      {org && projectId && se && (
        <>
          {sep()}
          <ScopeSwitcher
            icon={<Box strokeWidth={1.5} />}
            label={env ? serviceEnvLabel(env) : gone ? `${serviceEnvLabel(gone)} (deleted)` : "Service"}
            placeholder="Find service…"
            items={envs.map((e) => ({ id: e.id, label: serviceEnvLabel(e), hint: e.service_type }))}
            currentId={se}
            onSelect={switchService}
            onClear={() => go(paths.project(org, projectId))}
          />
        </>
      )}
      {staticData?.crumb === "deployment" && org && projectId && se ? (
        <>
          {sep("hidden @xl:inline")}
          <nav aria-label="Breadcrumb" className="hidden shrink-0 items-center gap-2 text-muted @xl:flex">
            <NavLink href={paths.deployments(org, projectId, se)} className="hidden hover:text-fg @4xl:inline">Deployments</NavLink>
            <span aria-hidden className="hidden text-faint @4xl:inline">/</span>
            {title === "Deployment" ? <span title={deploymentId} className="font-mono text-fg">{shortId(deploymentId ?? "")}</span> : (
              <>
                <NavLink href={paths.deployment(org, projectId, se, deploymentId ?? "")} title={deploymentId} className="font-mono hover:text-fg">{shortId(deploymentId ?? "")}</NavLink>
                <span aria-hidden className="text-faint">/</span>
                <span className="text-fg">{title}</span>
              </>
            )}
          </nav>
        </>
      ) : Array.isArray(staticData?.crumb) ? (
        <>
          {projectId && sep("hidden @xl:inline")}
          <nav aria-label="Breadcrumb" className={cn("shrink-0 items-center gap-2 whitespace-nowrap", projectId ? "hidden @xl:flex" : "hidden sm:flex")}>
            {staticData.crumb.map((c, i, all) => {
              const last = i === all.length - 1;
              const href = org ? crumbHrefs(all, { org, projectId, se })[i] : undefined;
              const cls = last ? "font-medium tracking-[var(--tracking-ui)]" : "text-muted";
              return (
                <span key={c} className={cn("items-center gap-2", last || !projectId ? "flex" : "hidden @4xl:flex")}>
                  {i > 0 && <span aria-hidden className={cn("text-faint", projectId && "hidden @4xl:inline")}>/</span>}
                  {href && href !== pathname ? <NavLink href={href} className={cn(cls, "hover:text-fg hover:underline")}>{c}</NavLink> : <span aria-current={last ? "page" : undefined} className={cls}>{c}</span>}
                </span>
              );
            })}
          </nav>
        </>
      ) : null}
      </div>
      {!deep && title && <h2 className={cn("hidden shrink-0 whitespace-nowrap font-medium tracking-[var(--tracking-ui)]", se ? "@4xl:block" : projectId ? "@2xl:block" : "md:block")}>{title}</h2>}
      <div className={cn("flex shrink-0 justify-end", !deep && "@2xl:min-w-fit @2xl:flex-1")}>
      {org && atLeast(role, "developer") && (
        <div className="relative">
          <DropMenu>
            <MenuTrigger asChild>
              <Button variant="secondary"><Plus strokeWidth={1.5} /><span className="max-sm:sr-only">Create New</span></Button>
            </MenuTrigger>
            <MenuContent className="grid w-[400px] grid-cols-2 gap-x-1">
              {atLeast(role, "admin") && <MenuItem onSelect={() => go(paths.importProject(org))}><span className="flex items-center gap-2"><FolderGit2 strokeWidth={1.5} /> Project</span></MenuItem>}
              <MenuItem onSelect={() => setCreating("deploy")}><span className="flex items-center gap-2"><Rocket strokeWidth={1.5} /> Deployment</span></MenuItem>
              {atLeast(role, "admin") && <MenuItem onSelect={() => setCreating("domain")}><span className="flex items-center gap-2"><Globe strokeWidth={1.5} /> Domain</span></MenuItem>}
              <MenuItem onSelect={() => setCreating("env")}><span className="flex items-center gap-2"><KeyRound strokeWidth={1.5} /> Environment Variable</span></MenuItem>
              <MenuItem onSelect={() => go(`/${org}/sandboxes?create=1`)}><span className="flex items-center gap-2"><Boxes strokeWidth={1.5} /> Sandbox</span></MenuItem>
              <MenuItem onSelect={() => go(`/${org}/stores?create=1`)}><span className="flex items-center gap-2"><Database strokeWidth={1.5} /> Store</span></MenuItem>
              {atLeast(role, "admin") && <MenuItem onSelect={() => go(`${paths.members(org)}?invite=1`)}><span className="flex items-center gap-2"><UserPlus strokeWidth={1.5} /> Team Member</span></MenuItem>}
            </MenuContent>
          </DropMenu>
          {org && creating && <Suspense fallback={null}><CreateSheets kind={creating} org={org} initial={{ projectId, se }} onClose={() => setCreating(undefined)} /></Suspense>}
        </div>
      )}
      </div>
      </div>
    </header>
  );
}
