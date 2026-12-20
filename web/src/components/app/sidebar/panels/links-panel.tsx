import { useParams } from "@tanstack/react-router";
import { paths } from "@/lib/paths";
import { NavLink } from "../../nav-link";
import { PanelHeader } from "../panel";

/** A panel of text-only rows (the settings sections): 36px, 10px left padding, active row filled. */
export function LinksPanel({ title, links, onBack }: { title: string; links: { label: string; href: string; exact?: boolean }[]; onBack: () => void }) {
  return (
    <div>
      <PanelHeader title={title} onBack={onBack} />
      {links.map((l) => (
        <NavLink key={l.href} href={l.href} exact={l.exact} className="flex h-9 items-center rounded-md pl-2.5 pr-2 tracking-[var(--tracking-ui)] hover:bg-hover data-[active]:bg-active data-[active]:font-medium">
          {l.label}
        </NavLink>
      ))}
    </div>
  );
}

export function OrgSettingsPanel({ onBack }: { onBack: () => void }) {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  return <LinksPanel title="Settings" onBack={onBack} links={[{ label: "General", href: paths.orgSettings(org), exact: true }]} />;
}

export function ProjectSettingsPanel({ onBack }: { onBack: () => void }) {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  return (
    <LinksPanel
      title="Settings"
      onBack={onBack}
      links={[
        { label: "General", href: paths.projectSettings(org, projectId), exact: true },
        { label: "Environments", href: paths.projectEnvironments(org, projectId) },
        { label: "Deploy hooks", href: paths.projectHooks(org, projectId) },
      ]}
    />
  );
}

export function ServiceSettingsPanel({ onBack }: { onBack: () => void }) {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  return (
    <LinksPanel
      title="Settings"
      onBack={onBack}
      links={[
        { label: "General", href: paths.serviceSettings(org, projectId, se), exact: true },
        { label: "Runtime", href: paths.serviceSettings(org, projectId, se, "runtime") },
        { label: "Environment", href: paths.serviceSettings(org, projectId, se, "environment") },
        { label: "Advanced", href: paths.serviceSettings(org, projectId, se, "advanced") },
      ]}
    />
  );
}
