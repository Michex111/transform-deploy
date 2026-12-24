import { GitHubMark } from "@/components/app/logo";
import { Card } from "@/components/ui/card";

/** This control plane runs without a GitHub App, so there is nothing to connect to or import from. */
export function NoGitHub() {
  return (
    <Card className="p-8 text-center">
      <GitHubMark className="mx-auto size-8" />
      <h2 className="mt-3 font-semibold">GitHub isn't set up here</h2>
      <p className="mx-auto mt-1 max-w-md text-muted">Importing repositories needs a GitHub App. Whoever runs this control plane sets one up with the CP_GITHUB_* settings.</p>
    </Card>
  );
}
