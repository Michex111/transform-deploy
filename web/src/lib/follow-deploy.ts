import type { QueryClient } from "@tanstack/react-query";
import { get } from "@/api/client";
import type { Push } from "@/api/types";
import { toast } from "@/components/ui/toaster";

const EVERY = 1_500;
const GIVE_UP = 60_000;

/**
 * After "Deploy": wait until the control plane has checked the commit and say what came of it when that is not a
 * deployment. "Nothing changed" and "not allowed" would otherwise look like a deploy that never shows up.
 */
export async function followDeploy(qc: QueryClient, at: { org: string; projectId: string; pushId: string; environment: string; services?: string[] }) {
  const path = `/api/v1/orgs/${encodeURIComponent(at.org)}/projects/${at.projectId}/pushes`;
  for (const start = Date.now(); Date.now() - start < GIVE_UP; ) {
    let push: Push | undefined;
    try {
      const { items } = await get<{ items: Push[] }>(path);
      push = items.find((p) => p.id === at.pushId);
      qc.setQueryData(["pushes", at.org, at.projectId], new Map(items.map((p) => [p.id, p])));
    } catch {
      return; // the pages show what they can; this was only about what to say
    }
    if (push?.status === "failed") return void toast.error(push.error ? `Couldn't deploy: ${push.error}` : "Couldn't deploy this commit.");
    if (push?.status === "ignored") return void toast.error(push.note ? `Nothing was deployed: ${push.note}` : "Nothing was deployed.");
    if (push?.status === "resolved") {
      const ours = push.decisions.filter((d) => d.environment === at.environment && (!at.services?.length || at.services.includes(d.service)));
      const refused = ours.find((d) => d.outcome === "error");
      if (refused) toast.error(`${refused.service}: ${refused.reason}`);
      else if (ours.every((d) => d.outcome === "skip")) toast.message("Nothing to deploy", { description: `${ours[0]?.reason ?? "No service changed in this commit"}. To deploy anyway, turn on “Redeploy even if nothing changed”.` });
      return;
    }
    await new Promise((r) => setTimeout(r, EVERY));
  }
}
