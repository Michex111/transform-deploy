import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

const BASE = "/acme/p/p-1/s/se-1/deployments";
const tabs = () => screen.findByRole("navigation", { name: "Deployment sections" });

describe("tabs", () => {
  it("has four tabs as links, the current one marked, and a breadcrumb that names the tab", async () => {
    const user = userEvent.setup();
    const router = openApp(`${BASE}/d-1`);
    const strip = await tabs();
    expect(within(strip).getAllByRole("link").map((a) => a.textContent)).toEqual(["Deployment", "Logs", "Instances", "Source"]);
    expect(within(strip).getByRole("link", { name: "Deployment" })).toHaveAttribute("aria-current", "page");
    const crumb = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumb).getByText("d-1")).toBeInTheDocument();

    await user.click(within(strip).getByRole("link", { name: "Source" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${BASE}/d-1/source`));
    expect(await within(screen.getByRole("navigation", { name: "Breadcrumb" })).findByText("Source")).toBeInTheDocument();
    expect(within(await tabs()).getByRole("link", { name: "Source" })).toHaveAttribute("aria-current", "page");
  });

  it("says when the deployment does not exist, keeping the way back", async () => {
    openApp(`${BASE}/nope`);
    expect((await screen.findAllByText("Deployment not found")).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Back to deployments" })).toBeInTheDocument();
  });
});

describe("deployment tab", () => {
  it("offers Visit on the live deployment only", async () => {
    openApp(`${BASE}/d-1`);
    const card = await screen.findByRole("region", { name: "Deployment details" });
    expect(await within(card).findByRole("link", { name: "Visit" })).toHaveAttribute("href", "https://api.storefront.acme.app");
  });
  it("does not offer Visit on an older deployment", async () => {
    openApp(`${BASE}/d-3`);
    const card = await screen.findByRole("region", { name: "Deployment details" });
    await within(card).findByText("81cbd17");
    expect(within(card).queryByRole("link", { name: "Visit" })).not.toBeInTheDocument();
  });

  it("rolls back from the actions menu", async () => {
    const user = userEvent.setup();
    openApp(`${BASE}/d-3`);
    await screen.findByRole("region", { name: "Deployment details" });
    await user.click(await screen.findByRole("button", { name: "More actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Instant Rollback" }));
    const dlg = await screen.findByRole("dialog", { name: "Roll back to 81cbd17?" });
    await user.click(within(dlg).getByRole("button", { name: "Roll Back" }));
    await waitFor(() => expect(db.serviceEnvs["p-1"]!.find((e) => e.id === "se-1")!.deployed_sha).toBe("81cbd17f30"));
  });

  it("links View Source to the tab and View on GitHub to the commit", async () => {
    const user = userEvent.setup();
    openApp(`${BASE}/d-3`);
    await user.click(await screen.findByRole("button", { name: "More actions" }));
    expect(await screen.findByRole("menuitem", { name: "View Source" })).toHaveAttribute("href", `${BASE}/d-3/source`);
    expect(await screen.findByRole("menuitem", { name: /View on GitHub/ })).toHaveAttribute("href", "https://github.com/acme/storefront/commit/81cbd17f30");
  });

  it("cancels a running build, which cancels its deployment", async () => {
    const user = userEvent.setup();
    openApp(`${BASE}/d-0`);
    await user.click(await screen.findByRole("button", { name: "Cancel Build" }));
    const dlg = await screen.findByRole("dialog", { name: "Cancel this build?" });
    await user.click(within(dlg).getByRole("button", { name: "Cancel Build" }));
    await waitFor(() => expect(db.deployments["se-1"]!.find((d) => d.id === "d-0")!.status).toBe("canceled"));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Cancel Build" })).not.toBeInTheDocument());
  });

  it("has no Cancel Build for a finished build or for a viewer", async () => {
    openApp(`${BASE}/d-1`);
    await screen.findByRole("region", { name: "Deployment details" });
    expect(screen.queryByRole("button", { name: "Cancel Build" })).not.toBeInTheDocument();
  });
  it("hides Cancel Build from viewers", async () => {
    openApp(`${BASE}/d-0`, "viewer");
    await screen.findByRole("region", { name: "Deployment details" });
    await screen.findByText("Deploy Targets");
    expect(screen.queryByRole("button", { name: "Cancel Build" })).not.toBeInTheDocument();
  });
});

describe("deploy targets", () => {
  it("lists each instance, marking one that was kept", async () => {
    const user = userEvent.setup();
    openApp(`${BASE}/d-1`);
    await user.click(await screen.findByRole("button", { name: /Deploy Targets/ }));
    expect(await screen.findByText("host-2:8001")).toBeInTheDocument();
    expect(screen.getByText("Kept")).toBeInTheDocument();
    expect(screen.getAllByText("running").length).toBeGreaterThanOrEqual(2);
  });

  it("shows why an instance failed and reveals the container's output on request", async () => {
    const user = userEvent.setup();
    openApp(`${BASE}/d-2`);
    await user.click(await screen.findByRole("button", { name: /Deploy Targets/ }));
    await screen.findAllByText(/health_check_failed/);
    const failures = screen.getAllByRole("alert").filter((a) => /health_check_failed/.test(a.textContent ?? "")); // both instances failed
    expect(failures).toHaveLength(2);
    expect(failures[0]).toHaveTextContent("did not answer /healthz");
    expect(screen.queryByText(/EADDRINUSE/)).not.toBeInTheDocument();
    await user.click(screen.getAllByRole("button", { name: /Container output/ })[0]!);
    expect(await screen.findByText(/EADDRINUSE/)).toBeInTheDocument();
  });

  it("says it is waiting while a build is still running", async () => {
    const user = userEvent.setup();
    openApp(`${BASE}/d-0`);
    await user.click(await screen.findByRole("button", { name: /Deploy Targets/ }));
    expect(await screen.findByText(/Waiting for the build/)).toBeInTheDocument();
  });
});

describe("instances tab", () => {
  it("lists the instances in a sortable table", async () => {
    const user = userEvent.setup();
    openApp(`${BASE}/d-1/instances`);
    const table = await screen.findByRole("table");
    expect(await within(table).findByText("host-1")).toBeInTheDocument();
    expect(within(table).getByText("Kept")).toBeInTheDocument();
    await user.click(within(table).getByRole("button", { name: "Instance" }));
    await user.click(within(table).getByRole("button", { name: "Instance" }));
    const first = within(table).getAllByRole("row")[1]!;
    expect(first).toHaveTextContent("#1"); // descending
  });
  it("is empty for a static site", async () => {
    openApp("/acme/p/p-1/s/se-2/deployments/d-5/instances");
    expect(await screen.findByText("No instances")).toBeInTheDocument();
  });
});

describe("source tab", () => {
  it("shows the commit, why it deployed and what it built", async () => {
    openApp(`${BASE}/d-1/source`);
    const commit = await screen.findByRole("region", { name: "Commit" });
    expect(await within(commit).findByText("fix: round cart totals to cents")).toBeInTheDocument();
    expect(within(commit).getByRole("link", { name: /View on GitHub/ })).toHaveAttribute("href", "https://github.com/acme/storefront/commit/86ea0e9c1f");

    const why = screen.getByRole("region", { name: "Why this deployed" });
    expect(await within(why).findByText("Built")).toBeInTheDocument();
    expect(within(why).getByText("src/**")).toBeInTheDocument();
    expect(within(why).getByText("src/orders/handler.ts")).toBeInTheDocument();

    const build = screen.getByRole("region", { name: "Build" });
    expect(await within(build).findByText("ck-86ea0e9c1f")).toBeInTheDocument();
    expect(within(build).getByRole("button", { name: "Copy digest" })).toBeInTheDocument();
  });

  it("explains a deployment that no push started", async () => {
    openApp(`${BASE}/d-4/source`);
    const why = await screen.findByRole("region", { name: "Why this deployed" });
    expect(await within(why).findByText(/not started by a push/)).toBeInTheDocument();
    expect(within(why).getByText("rollback")).toBeInTheDocument();
  });
});

describe("logs tab", () => {
  it("shows the service's logs scoped to the deployment, with a way out", async () => {
    openApp(`${BASE}/d-1/logs`);
    expect(await screen.findByText(/Logs written while deployment/)).toHaveTextContent("d-1");
    expect(screen.getByRole("link", { name: "All service logs" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1/logs");
    expect(await screen.findByRole("table", { name: "Runtime logs" })).toBeInTheDocument();
    expect(within(screen.getByLabelText("Panel", { selector: "div", exact: true })).getByText("Filters")).toBeInTheDocument(); // the sidebar drilled into its Logs panel
  });
  it("scopes the request to the deployment", async () => {
    openApp(`${BASE}/d-3/logs`);
    await screen.findByRole("table", { name: "Runtime logs" });
    await waitFor(() => expect(screen.getAllByRole("row").length).toBeLessThan(60)); // an older deployment has fewer lines
  });
});
