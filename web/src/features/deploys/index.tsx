import { useParams } from "@tanstack/react-router";
import { useDeployments } from "../../api/hooks";
import { Empty, Loading, ProblemBanner, StatusBadge } from "../../components/ui";
import { shortSha, timeAgo } from "../../lib/format";
import type { Feature } from "../registry";

function DeploysPage() {
  const { org, serviceEnvId } = useParams({ strict: false }) as { org: string; serviceEnvId: string };
  const deployments = useDeployments(org, serviceEnvId);
  if (deployments.isPending) return <Loading what="Loading deployments" />;
  if (deployments.error) return <ProblemBanner error={deployments.error} />;
  if (deployments.data.length === 0) return <Empty>This service has not been deployed yet.</Empty>;
  return (
    <table>
      <caption className="sr-only">Deployments, newest first</caption>
      <thead>
        <tr>
          <th scope="col">Status</th>
          <th scope="col">Commit</th>
          <th scope="col">Trigger</th>
          <th scope="col">Started</th>
          <th scope="col">Result</th>
        </tr>
      </thead>
      <tbody>
        {deployments.data.map((d) => (
          <tr key={d.id}>
            <td>
              <StatusBadge status={d.status} />
            </td>
            <td>
              <code>{shortSha(d.sha)}</code>
            </td>
            <td>{d.trigger.replace("_", " ")}</td>
            <td>{timeAgo(d.started_at ?? d.created_at)}</td>
            <td>{d.error ?? ""}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export const feature: Feature = {
  id: "deploys",
  section: "core",
  label: "Deploys",
  path: "deploys",
  component: DeploysPage,
};
