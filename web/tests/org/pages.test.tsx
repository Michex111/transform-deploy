import { screen, within } from "@testing-library/react";
import { openApp } from "../support/app";

describe("usage", () => {
  it("shows the plan, its instance types and the plan comparison", async () => {
    openApp("/acme/usage");
    expect(await screen.findByRole("heading", { name: "Team" })).toBeInTheDocument();
    expect(screen.getByText("Current plan")).toBeInTheDocument();
    const types = screen.getByRole("heading", { name: "Instance types" }).closest("section")!;
    expect(await within(types).findByText("Small")).toBeInTheDocument();
    expect(within(types).queryByText("Large")).not.toBeInTheDocument(); // the Team plan doesn't include it
    const compare = screen.getByRole("heading", { name: "Compare plans" }).closest("section")!;
    expect(await within(compare).findByText("Team (current)")).toBeInTheDocument();
    expect(within(compare).getByText("Hobby")).toBeInTheDocument();
  });
});

describe("usage meters", () => {
  it("meters each limit that has a count", async () => {
    openApp("/acme/usage");
    const services = await screen.findByRole("meter", { name: "Services" });
    expect(services).toHaveAttribute("aria-valuenow", "3");
    expect(services).toHaveAttribute("aria-valuemax", "25");
    expect(screen.getByRole("meter", { name: "Custom domains" })).toHaveAttribute("aria-valuenow", "3");
    expect(screen.getByRole("meter", { name: "Running builds" })).toHaveAttribute("aria-valuenow", "1");
    expect(screen.getByRole("meter", { name: "Largest disk" })).toHaveAttribute("aria-valuemax", String(20 * 2 ** 30));
    expect(screen.queryByText(/isn't available/)).not.toBeInTheDocument();
  });

  it("shows the limits alone when the control plane has no usage endpoint", async () => {
    openApp("/acme/usage", undefined, () => localStorage.setItem("mock_no_usage", "1"));
    expect(await screen.findByText(/Current usage isn't available/)).toBeInTheDocument();
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
    expect(screen.getAllByText("Services").length).toBeGreaterThan(0); // the limit itself is still listed
  });
});

describe("audit log", () => {
  it("lists entries for admins", async () => {
    openApp("/acme/audit", "admin");
    expect(await screen.findByText("member.update")).toBeInTheDocument();
    expect(screen.getByText("project.import")).toBeInTheDocument();
  });

  it("is for admins only", async () => {
    openApp("/acme/audit", "developer");
    expect(await screen.findByText("Admins only")).toBeInTheDocument();
  });

  it("is not in the sidebar below admin", async () => {
    openApp("/acme", "developer");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    expect(within(screen.getByRole("navigation", { name: "Main", hidden: true })).queryByRole("link", { name: "Audit log" })).not.toBeInTheDocument();
  });
});

describe("organization settings", () => {
  it("shows the org's details and opens the Settings panel in the sidebar", async () => {
    openApp("/acme/settings");
    expect(await screen.findByRole("textbox", { name: "Organization slug" })).toHaveValue("acme");
    expect(screen.getByRole("textbox", { name: "Organization ID" })).toHaveValue("org-1");
    const panel = screen.getByLabelText("Panel", { selector: "div", exact: true });
    expect(panel).not.toHaveAttribute("inert");
    expect(within(panel).getByRole("link", { name: "General" })).toHaveAttribute("aria-current", "page");
  });
});
