import { useParams, useRouter } from "@tanstack/react-router";
import { ExternalLink } from "lucide-react";
import { useState } from "react";
import { useProject } from "@/api/hooks";
import { useArchiveProject } from "@/api/project";
import { PageHeader } from "@/components/app/page-header";
import { ConfirmDialog } from "@/components/ui/confirm";
import { CopyButton } from "@/components/ui/copy-button";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/toaster";
import { DeleteProjectCard, ProjectProtectionCard, ProtectionExceptions } from "./protection-delete";
import { GitCard, NameCard, PauseCard } from "./project-cards";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";

const ro = (label: string, value: string) => <Input aria-label={label} readOnly value={value} className="font-mono" right={<CopyButton value={value} label={`Copy ${label.toLowerCase()}`} />} />;

export function ProjectGeneralPage() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const router = useRouter();
  const role = useRole(org);
  const project = useProject(org, projectId).data?.project;
  const archive = useArchiveProject(org, projectId);
  const [archiving, setArchiving] = useState(false);
  if (!project) return null;
  const name = project.full_name.split("/")[1] ?? project.full_name; // what destructive confirmations ask for
  const admin = atLeast(role, "admin");

  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <PageHeader title="General" description="Details of this project." />
      <NameCard org={org} projectId={projectId} project={project} admin={admin} />
      <FormCard title="Repository" description="The GitHub repository this project deploys." help={<>Imported {when(project.created_at)}.</>}>
        <div className="flex items-center gap-2">
          <div className="flex-1">{ro("Repository", project.full_name)}</div>
          <a href={`https://github.com/${project.full_name}`} target="_blank" rel="noreferrer" className="inline-flex h-9 items-center gap-1.5 rounded-md px-3 shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover">View <ExternalLink className="size-3.5" strokeWidth={1.5} /></a>
        </div>
      </FormCard>
      <FormCard title="Default Branch" description="Environments choose their own branch; this is the repository's default." help="Change an environment's branch on the Environments page.">{ro("Default branch", project.default_branch)}</FormCard>
      <FormCard title="Configuration File" description="The file in the repository that describes the project's services." help="Set when the project was imported.">{ro("Configuration file", project.config_path)}</FormCard>
      <FormCard title="Project ID" description="Use this ID when contacting support or calling the API.">{ro("Project ID", project.id)}</FormCard>
      <GitCard org={org} projectId={projectId} project={project} admin={admin} />
      <ProjectProtectionCard org={org} projectId={projectId} admin={admin} />
      <ProtectionExceptions org={org} projectId={projectId} admin={admin} />
      <section aria-label="Danger zone" className="space-y-4 border-t border-line pt-6">
        <h2 className="text-lg font-semibold tracking-[var(--tracking-ui)]">Danger Zone</h2>
        <PauseCard org={org} projectId={projectId} />
        <FormCard tone="danger" title="Archive Project" description="Pushes stop being processed. Running services are left alone, so nothing goes offline."
        help={admin ? "The repository can be imported again later." : "Only admins can archive a project."}
        action={{ label: "Archive Project", disabled: !admin, onClick: () => setArchiving(true) }} />
        <DeleteProjectCard org={org} projectId={projectId} name={name} admin={admin} />
      </section>
      <ConfirmDialog open={archiving} onOpenChange={setArchiving} tone="danger" title={`Archive ${name}?`} requireText={name} confirmLabel="Archive"
        description="Pushes to this repository will stop deploying. Services that are running keep running."
        onConfirm={async () => {
          await archive.mutateAsync();
          toast.success(`Archived ${project.full_name}`);
          router.history.push(paths.org(org));
        }} />
    </div>
  );
}
