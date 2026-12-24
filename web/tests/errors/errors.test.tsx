import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFailures } from "@/api/mock/router";
import { openApp } from "../support/app";

const S = "/acme/p/p-1/s/se-1";

/** Open a page with the requests matching `failing` answering 500. */
function openFailing(path: string, failing: RegExp) {
  openApp(path);
  mockFailures.push(failing);
}

// Each page, the request that fails, and the words it must never say instead of the error.
const PAGES: [name: string, path: string, failing: RegExp, never: RegExp][] = [
  ["environment variables", `${S}/env`, /\/service-envs\/[^/]+\/env$/, /No environment variables/],
  ["domains", `${S}/domains`, /\/domains$/, /No domains/],
  ["deployments", `${S}/deployments`, /\/deployments$/, /No deployments/],
  ["logs", `${S}/logs`, /\/logs$/, /No Runtime Logs/i],
  ["activity", "/acme/activity", /\/events$/, /Nothing yet/],
  ["members", "/acme/members", /\/members$/, /No members/],
  ["drives", "/acme/drives", /\/disks$/, /No Drives Yet/],
  ["daemons", "/acme/p/p-1/daemons", /\/daemons$/, /No Daemons Configured/],
  ["stores", "/acme/stores", /\/stores$/, /No databases yet/],
  ["deploy hooks", "/acme/p/p-1/settings/hooks", /\/deploy-hooks$/, /No deploy hooks/],
  ["webhooks", "/acme/settings/webhooks", /\/webhooks$/, /No webhooks/],
  ["compute", `${S}/compute`, /\/instances$/, /Nothing is running yet/],
  ["redirects", `${S}/cdn/redirects`, /\/redirects$/, /No redirects yet/],
  ["sandboxes", "/acme/sandboxes", /\/sandboxes$/, /Get Started/],
  ["a project's services", "/acme/p/p-1", /\/service-envs$/, /No services yet/],
  ["a service", `${S}/env`, /\/service-envs$/, /No environment variables/],
];

describe("a page that could not load", () => {
  it.each(PAGES)("says so on %s, and never that there is nothing", async (_name, path, failing, never) => {
    openFailing(path, failing);
    expect((await screen.findAllByRole("button", { name: "Retry" }, { timeout: 4000 })).length).toBeGreaterThan(0);
    expect(screen.getAllByRole("alert").some((a) => /Couldn't load/.test(a.textContent ?? ""))).toBe(true);
    expect(screen.queryByText(never)).not.toBeInTheDocument();
  });

  it("loads again on Retry", async () => {
    openFailing(`${S}/env`, /\/service-envs\/[^/]+\/env$/);
    const retry = await screen.findByRole("button", { name: "Retry" });
    mockFailures.length = 0;
    await userEvent.click(retry);
    expect(await screen.findByRole("list", { name: "Environment variables" })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument());
  });
});

describe("answers that are not failures", () => {
  const noGitHub = { match: /\/github\/installations$/, status: 501, code: "github_not_configured", detail: "this control plane has no GitHub integration" };

  it.each([["/acme/new"], ["/acme/settings/git"]])("says GitHub isn't set up on %s, with nothing to retry or connect", async (path) => {
    openApp(path, undefined, (d) => {
      d.account.identities = []; // even with no linked account
    });
    mockFailures.push(noGitHub);
    expect(await screen.findByRole("heading", { name: "GitHub isn't set up here" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect GitHub" })).not.toBeInTheDocument();
  });

  it("shows a service that was never deployed as having no logs yet", async () => {
    openFailing(`${S}/logs`, /never/);
    mockFailures.push({ match: /\/logs$/, status: 409, code: "not_deployed", detail: "this service environment has not been deployed yet" });
    expect(await screen.findByRole("heading", { name: "Nothing is deployed yet" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });
});
