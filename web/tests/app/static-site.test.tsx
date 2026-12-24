import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { hasPage } from "@/lib/service-type";
import { openApp } from "../support/app";

afterEach(() => localStorage.removeItem("service-types"));
const S = "/acme/p/p-1/s/se-2";
const nav = async () => within(await screen.findByRole("navigation", { name: "Main", hidden: true }));
const links = (n: Awaited<ReturnType<typeof nav>>) => n.getAllByRole("link", { hidden: true }).map((a) => a.textContent);

describe("a static site's dashboard has only what a static site has", () => {
  it("in the sidebar, also before its type is known", async () => {
    openApp(S);
    const n = await nav();
    for (const l of ["Logs", "Traces", "Compute", "Disk", "Shell", "Environment Variables"]) expect(n.queryByRole("link", { name: l, hidden: true })).not.toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "web" });
    expect(links(await nav())).toEqual(["Overview", "Deployments", "Analytics", "Speed Insights", "Observability", "Firewall", "CDN", "Connect", "Domains", "Settings"]);
  });
  it("in the Observability and Settings panels", async () => {
    openApp(`${S}/observability`);
    const panel = within(await screen.findByLabelText("Panel"));
    expect(await panel.findByRole("link", { name: "Edge Requests" })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("main")).toBeInTheDocument());
    for (const l of ["Instances", "Disks"]) expect(panel.queryByRole("link", { name: l })).not.toBeInTheDocument();
    expect(panel.queryByText("Compute")).not.toBeInTheDocument();
    cleanup();
    openApp(`${S}/settings`);
    const settings = within(await screen.findByLabelText("Panel"));
    expect(await settings.findByRole("link", { name: "Advanced" })).toBeInTheDocument();
    expect(settings.queryByRole("link", { name: "Runtime" })).not.toBeInTheDocument();
  });
  it("in a deployment's tabs", async () => {
    openApp(`${S}/deployments/d-5`);
    const tabs = within(await screen.findByRole("navigation", { name: "Deployment sections" }));
    expect(await screen.findByRole("region", { name: "Deployment details" })).toBeInTheDocument();
    expect(tabs.getAllByRole("link").map((a) => a.textContent)).toEqual(["Deployment", "Source"]);
    expect(screen.queryByText("Deploy Targets")).not.toBeInTheDocument();
  });
  it("in Find", async () => {
    const user = userEvent.setup();
    openApp(S);
    await screen.findByRole("heading", { level: 1, name: "web" });
    await user.keyboard("f");
    await user.type(await screen.findByRole("combobox"), "shell");
    await waitFor(() => expect(screen.queryByRole("option", { name: /^Shell/ })).not.toBeInTheDocument());
  });
  it("and switching to it from a page it lacks opens its overview", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-1/disk");
    await user.click(await screen.findByRole("button", { name: /Switch find service/ }));
    await user.click(await screen.findByRole("option", { name: /web · production/ }));
    await waitFor(() => expect(router.state.location.pathname).toBe(S));
  });
  it("a container keeps all of it", async () => {
    openApp("/acme/p/p-1/s/se-1");
    const n = await nav();
    for (const l of ["Logs", "Traces", "Compute", "Disk", "Shell", "Environment Variables"]) expect(await n.findByRole("link", { name: l })).toBeInTheDocument();
  });
  it("hasPage", () => {
    expect(hasPage("static", "logs")).toBe(false);
    expect(hasPage("static", "observability/instances/cpu")).toBe(false);
    expect(hasPage("static", "observability")).toBe(true);
    expect(hasPage("static", "deployments")).toBe(true);
    expect(hasPage("container", "shell")).toBe(true);
    expect(hasPage(undefined, "shell")).toBe(true);
  });
});
