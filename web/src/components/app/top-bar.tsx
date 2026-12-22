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
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import type { CreateKind } from "@/features/create/create-sheets";
import { Wordmark } from "./logo";
import { NavLink } from "./nav-link";
import { ScopeSwitcher } from "./scope-switcher";

const CreateSheets = lazy(() => import("@/features/create/create-sheets").then((m) => ({ default: m.CreateSheets })));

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
  const go = (href: string) => router.history.push(href);
  const title = staticData?.title;
  useEffect(() => {
    document.title = title ? `${title} · Transform` : "Transform";
  }, [title]);

  // Switching service keeps the section (logs stays logs); a deployment page goes back to its list.
  const switchService = (id: string) => go(pathname.replace(/\/s\/[^/]+/, `/s/${id}`).replace(/(\/deployments)\/[^/]+.*$/, "$1"));

  return (
    <header className="relative flex h-14 shrink-0 items-center gap-2 border-b border-line px-4">
      {collapsed && (
        <Tooltip content="Open sidebar">
          <Button variant="ghost" size="icon" aria-label="Open sidebar" onClick={onShow} className="hidden md:inline-flex">
            <PanelLeft strokeWidth={1.5} />
          </Button>
        </Tooltip>
      )}
      <Button variant="ghost" size="icon" aria-label="Open navigation" onClick={onOpenMobile} className="md:hidden"><Menu strokeWidth={1.5} /></Button>
      <span className="hidden sm:inline md:hidden"><Wordmark /></span>
      {org && projectId && (
        <>
          <span className="hidden h-5 w-px bg-line md:block" />
          <div className={se ? "hidden md:block" : undefined}>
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
          <span aria-hidden className="hidden text-faint md:inline">/</span>
          <ScopeSwitcher
            icon={<Box strokeWidth={1.5} />}
            label={env ? serviceEnvLabel(env) : "Service"}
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
          <span aria-hidden className="hidden text-faint md:inline">/</span>
          <nav aria-label="Breadcrumb" className="hidden min-w-0 items-center gap-2 text-muted md:flex">
            <NavLink href={paths.deployments(org, projectId, se)} className="hover:text-fg">Deployments</NavLink>
            <span aria-hidden>/</span>
            {title === "Deployment" ? <span className="font-mono text-fg">{deploymentId}</span> : (
              <>
                <NavLink href={paths.deployment(org, projectId, se, deploymentId ?? "")} className="font-mono hover:text-fg">{deploymentId}</NavLink>
                <span aria-hidden>/</span>
                <span className="text-fg">{title}</span>
              </>
            )}
          </nav>
        </>
      ) : Array.isArray(staticData?.crumb) ? (
        <>
          {projectId && <span aria-hidden className="hidden text-faint md:inline">/</span>}
          <nav aria-label="Breadcrumb" className="hidden min-w-0 items-center gap-2 md:flex">
            {staticData.crumb.map((c, i, all) => {
              const last = i === all.length - 1;
              const href = org ? crumbHrefs(all, { org, projectId, se })[i] : undefined;
              const cls = last ? "font-medium tracking-[var(--tracking-ui)]" : "text-muted";
              return (
                <span key={c} className="flex items-center gap-2">
                  {i > 0 && <span aria-hidden className="text-faint">/</span>}
                  {href && href !== pathname ? <NavLink href={href} className={cn(cls, "hover:text-fg hover:underline")}>{c}</NavLink> : <span aria-current={last ? "page" : undefined} className={cls}>{c}</span>}
                </span>
              );
            })}
          </nav>
        </>
      ) : (
        <div className="pointer-events-none absolute inset-x-0 hidden justify-center md:flex">
          <h2 className="font-medium tracking-[var(--tracking-ui)]">{staticData?.title}</h2>
        </div>
      )}
      {org && atLeast(role, "developer") && (
        <div className="relative ml-auto">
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
    </header>
  );
}
