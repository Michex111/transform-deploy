import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

const card = () => screen.findByRole("region", { name: "Current deployment" });

describe("current deployment card", () => {
  it("shows what is live: id, domain, status, creator and source", async () => {
    openApp("/acme/p/p-1/s/se-1");
    const c = await card();
    expect(await within(c).findByRole("heading", { name: "Production Deployment" })).toBeInTheDocument();
    expect(await within(c).findByRole("link", { name: "d-1" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1/deployments/d-1");
    expect(await within(c).findByRole("link", { name: /api\.storefront\.acme\.app/ })).toHaveAttribute("href", "https://api.storefront.acme.app");
    expect(await within(c).findByText("Ready")).toBeInTheDocument();
    expect(await within(c).findByText("fix: round cart totals to cents")).toBeInTheDocument();
    expect(within(c).getByText("86ea0e9")).toBeInTheDocument();
    expect(within(c).getByText(/To update the production deployment, push to/)).toBeInTheDocument();
  });

  it("links to the commit on GitHub and to Visit", async () => {
    openApp("/acme/p/p-1/s/se-1");
    const c = await card();
    expect(await within(c).findByRole("link", { name: "View commit on GitHub" })).toHaveAttribute("href", "https://github.com/acme/storefront/commit/86ea0e9c1f");
    expect(await within(c).findByRole("link", { name: "Visit" })).toHaveAttribute("href", "https://api.storefront.acme.app");
  });

  it("lists every domain in the Visit menu, and the service with only an unverified domain can't be visited", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-2");
    const c = await card();
    await within(c).findByRole("link", { name: "Visit" });
    await user.click(within(c).getByRole("button", { name: "More options" }));
    expect(await screen.findByRole("menuitem", { name: /storefront\.acme\.app/ })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /shop\.acme\.example/ })).toBeInTheDocument();
  });

  it("disables Visit until a domain is verified", async () => {
    openApp("/acme/p/p-2/s/se-4");
    const c = await card();
    await within(c).findByText("docs.acme.dev");
    expect(within(c).getByRole("button", { name: "Visit" })).toBeDisabled();
    expect(screen.getByText("Unverified")).toBeInTheDocument(); // in the Domains card
  });

  it("says so when nothing is deployed", async () => {
    openApp("/acme/p/p-1/s/se-3", undefined, (d) => {
      d.serviceEnvs["p-1"]!.find((e) => e.id === "se-3")!.current_deployment_id = null;
    });
    expect(await screen.findByText("Nothing is deployed yet")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Instant Rollback/ })).not.toBeInTheDocument();
  });
});

describe("instant rollback", () => {
  it("rolls back to an earlier release and the card shows it", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1");
    const c = await card();
    await within(c).findByText("86ea0e9");
    await user.click(within(c).getByRole("button", { name: /Instant Rollback/ }));
    const sheet = await screen.findByRole("dialog", { name: "Instant Rollback" });
    const options = within(sheet).getAllByRole("radio");
    expect(options).toHaveLength(2); // d-3 and d-4: the failed and the running builds are not offered
    await user.click(within(sheet).getByRole("radio", { name: /5d12a70/ }));
    await user.click(within(sheet).getByRole("button", { name: "Roll Back" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(await within(c).findByText("5d12a70")).toBeInTheDocument();
    expect(db.deployments["se-1"]!.find((d) => d.id === "d-1")!.status).toBe("superseded");
    expect(db.serviceEnvs["p-1"]!.find((e) => e.id === "se-1")!.deployed_sha).toBe("5d12a70ec9");
    expect(within(c).getByText("Rollback")).toBeInTheDocument(); // the new deployment's source line names its trigger
  });

  it("is disabled when there is nothing earlier, and hidden from viewers", async () => {
    openApp("/acme/p/p-1/s/se-2");
    const c = await card();
    await within(c).findByText("86ea0e9");
    expect(within(c).getByRole("button", { name: /Instant Rollback/ })).toBeDisabled();
  });
  it("is not offered to viewers", async () => {
    openApp("/acme/p/p-1/s/se-1", "viewer");
    const c = await card();
    await within(c).findByText("86ea0e9");
    expect(within(c).queryByRole("button", { name: /Instant Rollback/ })).not.toBeInTheDocument();
  });
});

describe("environment variables out of date", () => {
  it("warns and redeploys", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-3");
    const banner = (await screen.findByText(/Environment variables changed/)).closest("[role=status]") as HTMLElement; // se-3 is asleep too, so there are two banners
    expect(banner).toHaveTextContent(/Environment variables changed/);
    await user.click(within(banner).getByRole("button", { name: "Redeploy" }));
    await waitFor(() => expect(screen.queryByText(/Environment variables changed/)).not.toBeInTheDocument());
    expect(db.deployments["se-3"]!.some((d) => d.trigger === "manual" && d.status === "in_progress")).toBe(true);
  });
  it("is quiet when the running service has the latest variables", async () => {
    openApp("/acme/p/p-1/s/se-1");
    await card();
    await screen.findAllByRole("link", { name: /api\.storefront\.acme\.app/ });
    expect(await screen.findByRole("link", { name: "d-1" })).toBeInTheDocument(); // loaded
    expect(screen.queryByText(/Environment variables changed/)).not.toBeInTheDocument();
  });
});

describe("configuration row", () => {
  it("is collapsed, counts overrides, and shows where each value comes from", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-3");
    const toggle = await screen.findByRole("button", { name: /Configuration/ });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(await within(toggle).findByText("1 override")).toBeInTheDocument();
    await user.click(toggle);
    const list = await screen.findByRole("list", { name: "Settings" });
    const row = within(list).getByText("run.instance_type").closest("li")!;
    expect(within(row).getByText("override")).toBeInTheDocument();
    expect(within(list).getByText("run.instances").closest("li")).toHaveTextContent("default");
  });
});

describe("cards", () => {
  it("shows instances, domains and recent activity", async () => {
    openApp("/acme/p/p-1/s/se-1");
    const inst = await screen.findByRole("region", { name: "Instances" });
    expect(await within(inst).findByText("2 of 2 running")).toBeInTheDocument();
    expect(within(inst).getByText(/small · 0.5 vCPU/)).toBeInTheDocument();
    expect(within(inst).getAllByText("running")).toHaveLength(2);
    const activity = screen.getByRole("region", { name: "Recent activity" });
    expect((await within(activity).findAllByRole("listitem")).length).toBeGreaterThan(1);
    expect(within(activity).getByRole("link", { name: "View all" })).toHaveAttribute("href", "/acme/p/p-1/activity");
    expect(within(screen.getByRole("region", { name: "Domains" })).getByText("api.storefront.acme.app")).toBeInTheDocument();
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Metrics" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1/observability/instances"); // the card, not the sidebar
  });

  it("a static site shows nothing about a process it does not have", async () => {
    openApp("/acme/p/p-1/s/se-2");
    expect(await screen.findByRole("region", { name: "Domains" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Instances" })).not.toBeInTheDocument();
    const metrics = screen.getByRole("link", { name: "Metrics" });
    expect(metrics).toHaveAttribute("href", "/acme/p/p-1/s/se-2/observability");
    expect(within(metrics).queryByText("CPU")).not.toBeInTheDocument();
    expect(within(screen.getByRole("main")).queryByRole("link", { name: /Logs/ })).not.toBeInTheDocument();
  });

  it("adds a domain from the card", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1");
    await user.click(await screen.findByRole("button", { name: "Add domain" }));
    expect(await screen.findByRole("dialog", { name: "Add Domain" })).toBeInTheDocument();
  });
});

describe("service navigation", () => {
  it("has Overview first, highlighted on this page", async () => {
    openApp("/acme/p/p-1/s/se-1");
    await card();
    const nav = within(screen.getByRole("navigation", { name: "Main", hidden: true }));
    expect(nav.getAllByRole("link").map((a) => a.textContent)).toEqual(["Overview", "Deployments", "Logs", "Traces", "Analytics", "Speed Insights", "Observability", "Firewall", "CDN", "Compute", "Disk", "Shell", "Connect", "Environment Variables", "Domains", "Settings"]);
    expect(nav.getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    expect(nav.getByRole("link", { name: "Deployments" })).not.toHaveAttribute("aria-current");
  });
});
