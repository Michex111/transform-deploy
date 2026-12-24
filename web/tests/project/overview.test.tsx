import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

describe("project overview", () => {
  it("shows each service with a row per environment, linking to its overview", async () => {
    openApp("/acme/p/p-1");
    const api = await screen.findByRole("region", { name: "api" });
    expect(await within(api).findByRole("link", { name: "Open api in production" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1");
    expect(within(api).getByRole("link", { name: "Open api in staging" })).toHaveAttribute("href", "/acme/p/p-1/s/se-3");
    expect(within(screen.getByRole("region", { name: "web" })).getAllByRole("link")).toHaveLength(1);
    expect(await within(api).findByText("Building")).toBeInTheDocument(); // the production build in progress
  });

  it("a row's menu opens the service's logs", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1");
    await user.click(await screen.findByRole("button", { name: "Actions for api in production" }));
    await user.click(await screen.findByRole("menuitem", { name: /Logs/ }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/logs"));
  });

  it("Deploy opens the sheet; its menu deploys an environment in one click", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1");
    await screen.findByRole("region", { name: "api" });
    await user.click(screen.getByRole("button", { name: "Deploy" }));
    expect(await screen.findByRole("dialog", { name: "Create Deployment" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: "More options" }));
    await user.click(await screen.findByRole("menuitem", { name: /Deploy staging/ }));
    await waitFor(() => expect(db.deployments["se-3"]!.some((d) => d.trigger === "manual")).toBe(true));
    expect(db.deployments["se-1"]!.some((d) => d.trigger === "manual")).toBe(false);
  });

  it("links to GitHub, and viewers can't deploy", async () => {
    openApp("/acme/p/p-1", "viewer");
    await screen.findByRole("region", { name: "api" });
    expect(screen.getByRole("link", { name: "Open on GitHub" })).toHaveAttribute("href", "https://github.com/acme/storefront");
    expect(screen.queryByRole("button", { name: "Deploy" })).not.toBeInTheDocument();
  });
});

describe("project activity", () => {
  it("shows only this project's events", async () => {
    openApp("/acme/p/p-2/activity");
    const list = await screen.findByRole("list", { name: "Events" });
    expect((await within(list).findAllByText(/docs-site · site · production/)).length).toBeGreaterThan(0);
    expect(within(list).queryByText(/storefront/)).not.toBeInTheDocument();
    expect(screen.getByText(/this project's services/)).toBeInTheDocument();
  });

  it("is in the project sidebar", async () => {
    openApp("/acme/p/p-1");
    await screen.findByRole("region", { name: "api" });
    const nav = within(screen.getByRole("navigation", { name: "Main", hidden: true }));
    expect(nav.getAllByRole("link").map((a) => a.textContent)).toEqual(["Overview", "Activity", "Storage", "Environment Variables", "Daemons", "Settings"]);
  });
});
