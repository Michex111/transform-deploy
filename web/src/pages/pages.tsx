import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useState, type FormEvent } from "react";
import {
  useCreateOrg,
  useHosts,
  useImportProject,
  useInstallations,
  useMe,
  useOrgs,
  useProject,
  useProjects,
  usePushes,
  useRepos,
  useServiceEnvs,
} from "../api/hooks";
import type { Decision, Push } from "../api/types";
import { Empty, Loading, ProblemBanner, StatusBadge } from "../components/ui";
import { formatBytes, shortSha, timeAgo } from "../lib/format";

export function SignInPage() {
  const here = window.location.pathname + window.location.search;
  const back = encodeURIComponent(here === "/" ? "/" : here);
  return (
    <main className="narrow">
      <h1>Sign in to Transform</h1>
      <p className="muted">Deploy the services in your repositories, and only the ones that changed.</p>
      <p>
        <a className="button" href={`/auth/login?return_to=${back}`}>
          Sign in with your Transform account
        </a>
      </p>
      <p>
        <a href="/auth/github/login">Sign in with GitHub</a>
      </p>
    </main>
  );
}

export function HomePage() {
  const orgs = useOrgs();
  const navigate = useNavigate();
  const create = useCreateOrg();
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  if (orgs.isPending) return <Loading what="Loading your organizations" />;
  if (orgs.error) return <ProblemBanner error={orgs.error} />;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate({ name, slug }, { onSuccess: (m) => void navigate({ to: "/orgs/$org", params: { org: m.org.slug } }) });
  };
  return (
    <main>
      <h1>Your organizations</h1>
      {orgs.data.length === 0 ? <Empty>You are not in an organization yet. Create one to get started.</Empty> : null}
      <ul className="cards">
        {orgs.data.map((m) => (
          <li key={m.org.id}>
            <Link to="/orgs/$org" params={{ org: m.org.slug }}>
              {m.org.name}
            </Link>
            <span className="muted">
              {m.org.slug} · {m.role}
            </span>
          </li>
        ))}
      </ul>
      <h2>Create an organization</h2>
      <form onSubmit={submit} className="stack">
        <label>
          Name
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} />
        </label>
        <label>
          Short name (used in service addresses)
          <input
            value={slug}
            onChange={(e) => setSlug(e.target.value.toLowerCase())}
            required
            pattern="[a-z][a-z0-9\-]{1,28}[a-z0-9]"
            title="3 to 30 letters, digits or hyphens, starting with a letter"
          />
        </label>
        <ProblemBanner error={create.error} />
        <button type="submit" disabled={create.isPending}>
          Create organization
        </button>
      </form>
    </main>
  );
}

export function ProjectsPage() {
  const { org } = useParams({ strict: false }) as { org: string };
  const projects = useProjects(org);
  return (
    <main>
      <div className="toolbar">
        <h1>Projects</h1>
        <Link className="button" to="/orgs/$org/import" params={{ org }}>
          Import a repository
        </Link>
      </div>
      {projects.isPending ? <Loading what="Loading projects" /> : null}
      <ProblemBanner error={projects.error} />
      {projects.data?.length === 0 ? <Empty>No projects yet. Import a repository to deploy it.</Empty> : null}
      <ul className="cards">
        {projects.data?.map((p) => (
          <li key={p.id}>
            <Link to="/orgs/$org/projects/$projectId" params={{ org, projectId: p.id }}>
              {p.full_name}
            </Link>
            <span className="muted">branch {p.default_branch}</span>
          </li>
        ))}
      </ul>
    </main>
  );
}

export function ImportPage() {
  const { org } = useParams({ strict: false }) as { org: string };
  const installations = useInstallations(org);
  const [chosen, setChosen] = useState<string>();
  const installation = chosen ?? installations.data?.items[0]?.id;
  const repos = useRepos(org, installation);
  const importer = useImportProject(org);
  const navigate = useNavigate();

  if (installations.isPending) return <Loading what="Loading GitHub connections" />;
  if (installations.error) return <ProblemBanner error={installations.error} />;
  return (
    <main>
      <h1>Import a repository</h1>
      {installations.data.items.length === 0 ? (
        <Empty>
          No GitHub account is connected yet. <a href={installations.data.connect_path}>Connect GitHub</a> and choose the
          repositories Transform may read.
        </Empty>
      ) : (
        <>
          <label>
            GitHub account{" "}
            <select value={installation} onChange={(e) => setChosen(e.target.value)}>
              {installations.data.items.map((i) => (
                <option key={i.id} value={i.id}>
                  {i.account_login}
                </option>
              ))}
            </select>
          </label>{" "}
          <a href={installations.data.connect_path}>Add another</a>
          {repos.isPending ? <Loading what="Loading repositories" /> : null}
          <ProblemBanner error={repos.error ?? importer.error} />
          <ul className="cards">
            {repos.data?.map((r) => (
              <li key={r.repo_id}>
                <span>{r.full_name}</span>
                <span className="muted">{r.private ? "private" : "public"}</span>
                {r.project_id ? (
                  <Link to="/orgs/$org/projects/$projectId" params={{ org, projectId: r.project_id }}>
                    Open
                  </Link>
                ) : (
                  <button
                    disabled={r.archived || importer.isPending || !installation}
                    onClick={() =>
                      installation &&
                      importer.mutate(
                        { installation_id: installation, repo_id: r.repo_id },
                        { onSuccess: (p) => void navigate({ to: "/orgs/$org/projects/$projectId", params: { org, projectId: p.project.id } }) },
                      )
                    }
                  >
                    Import
                  </button>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
    </main>
  );
}

function DecisionRow({ d }: { d: Decision }) {
  return (
    <li>
      <strong>{d.service}</strong> <span className="muted">({d.environment})</span> <StatusBadge status={d.outcome === "build" ? "in_progress" : d.outcome === "redeploy" ? "pending" : "skipped"} />{" "}
      {d.outcome} — <span>{d.reason}</span>
    </li>
  );
}

function PushCard({ p }: { p: Push }) {
  return (
    <li className="push">
      <div className="toolbar">
        <span>
          <code>{shortSha(p.after_sha)}</code> {p.message.split("\n")[0]}
        </span>
        <span className="muted">
          {p.pusher} · {timeAgo(p.received_at)} · <StatusBadge status={p.status} />
        </span>
      </div>
      {p.error ? <div className="banner error">{p.error}</div> : null}
      {p.note ? <div className="muted">{p.note}</div> : null}
      {p.decisions.length > 0 ? <ul className="decisions">{p.decisions.map((d) => <DecisionRow key={`${d.service}/${d.environment}`} d={d} />)}</ul> : null}
    </li>
  );
}

export function ProjectPage() {
  const { org, projectId } = useParams({ strict: false }) as { org: string; projectId: string };
  const project = useProject(org, projectId);
  const services = useServiceEnvs(org, projectId);
  const pushes = usePushes(org, projectId);
  if (project.isPending) return <Loading what="Loading the project" />;
  if (project.error) return <ProblemBanner error={project.error} />;
  return (
    <main>
      <h1>{project.data.project.full_name}</h1>
      <h2>Services</h2>
      <ProblemBanner error={services.error} />
      {services.data?.length === 0 ? <Empty>No services yet. Push a transform.yaml to the repository.</Empty> : null}
      <table>
        <thead>
          <tr>
            <th scope="col">Service</th>
            <th scope="col">Environment</th>
            <th scope="col">Deployed</th>
            <th scope="col">Runs on</th>
          </tr>
        </thead>
        <tbody>
          {services.data?.map((s) => (
            <tr key={s.id}>
              <td>
                <Link to="/orgs/$org/services/$serviceEnvId" params={{ org, serviceEnvId: s.id }}>
                  {s.service_name}
                </Link>{" "}
                {s.service_status === "orphaned" ? <StatusBadge status="orphaned" /> : null}
              </td>
              <td>{s.environment_name}</td>
              <td>
                <code>{shortSha(s.deployed_sha)}</code>
              </td>
              <td>{s.host ?? "—"}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <h2>Pushes</h2>
      <p className="muted">Every push, and what was decided for each service: built, redeployed or skipped, and why.</p>
      <ProblemBanner error={pushes.error} />
      {pushes.data?.length === 0 ? <Empty>No pushes yet.</Empty> : null}
      <ol className="pushes">{pushes.data?.map((p) => <PushCard key={p.id} p={p} />)}</ol>
    </main>
  );
}

export function HostsPage() {
  const me = useMe();
  const admin = me.data?.is_platform_admin ?? false;
  const hosts = useHosts(admin);
  if (me.isPending) return <Loading />;
  if (!admin) return <main><Empty>Hosts are managed by platform administrators.</Empty></main>;
  return (
    <main>
      <h1>Hosts</h1>
      {hosts.isPending ? <Loading what="Loading hosts" /> : null}
      <ProblemBanner error={hosts.error} />
      <table>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Status</th>
            <th scope="col">CPUs</th>
            <th scope="col">Memory</th>
            <th scope="col">Agent</th>
            <th scope="col">Capabilities</th>
            <th scope="col">Last seen</th>
          </tr>
        </thead>
        <tbody>
          {hosts.data?.map((h) => (
            <tr key={h.id}>
              <td>{h.name}</td>
              <td>
                <StatusBadge status={h.status} />
              </td>
              <td>{h.cpus ?? "—"}</td>
              <td>{formatBytes(h.mem_total)}</td>
              <td>{h.agent_version || "—"}</td>
              <td>{h.capabilities.join(", ") || "—"}</td>
              <td>{timeAgo(h.last_seen_at)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </main>
  );
}

export function NotFoundPage() {
  return (
    <main>
      <h1>Page not found</h1>
      <p>
        <Link to="/">Go to your organizations</Link>
      </p>
    </main>
  );
}
