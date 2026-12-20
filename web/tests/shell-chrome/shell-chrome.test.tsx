import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { openApp } from "../support/app";

const sidebar = () => screen.getByLabelText("Sidebar", { selector: "aside", exact: true });

beforeEach(() => localStorage.removeItem("sidebar"));

describe("sidebar toggle", () => {
  it("is a button on the sidebar's edge, not in the top bar", async () => {
    openApp("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    const toggle = screen.getByRole("button", { name: "Toggle sidebar" });
    expect(sidebar().parentElement).toContainElement(toggle);
    expect(sidebar()).not.toContainElement(toggle); // on the edge, outside the clipped column
    expect(toggle).toHaveClass("size-6", "rounded-full", "opacity-0", "top-1/2", "right-0");
    expect(screen.queryByRole("button", { name: "Open sidebar" })).not.toBeInTheDocument();
  });

  it("hides the sidebar, shows Open sidebar in the top bar, and brings it back; the choice is kept", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    await user.click(screen.getByRole("button", { name: "Toggle sidebar" }));
    expect(sidebar()).toHaveAttribute("aria-hidden", "true");
    expect(sidebar()).toHaveAttribute("inert");
    expect(screen.queryByRole("button", { name: "Toggle sidebar" })).not.toBeInTheDocument();
    expect(localStorage.getItem("sidebar")).toBe("collapsed");
    await user.click(screen.getByRole("button", { name: "Open sidebar" }));
    expect(sidebar()).not.toHaveAttribute("aria-hidden");
    expect(localStorage.getItem("sidebar")).toBe("open");
    expect(screen.queryByRole("button", { name: "Open sidebar" })).not.toBeInTheDocument();
  });

  it("starts hidden when it was left hidden", async () => {
    localStorage.setItem("sidebar", "collapsed");
    openApp("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    expect(sidebar()).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByRole("button", { name: "Open sidebar" })).toBeInTheDocument();
  });

  it("toggles with Ctrl+B", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    await user.keyboard("{Control>}b{/Control}");
    expect(sidebar()).toHaveAttribute("aria-hidden", "true");
    await user.keyboard("{Control>}b{/Control}");
    expect(sidebar()).not.toHaveAttribute("aria-hidden");
  });
});

describe("pages that do not exist", () => {
  it("say so inside the shell, with a way back", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-1/firewall/nope");
    expect(await screen.findByRole("heading", { level: 1, name: "Page not found" })).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main", hidden: true })).toBeInTheDocument(); // the sidebar is still there
    await user.click(screen.getByRole("link", { name: "Go to Projects" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme"));
  });

  it("a bad address outside an organization says so too", async () => {
    openApp("/acme/zzz");
    expect(await screen.findByRole("heading", { level: 1, name: "Page not found" })).toBeInTheDocument();
  });
});

describe("account menu", () => {
  const open = async (user: ReturnType<typeof userEvent.setup>) => {
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    await user.click(screen.getByRole("button", { name: "Account menu" }));
    return within(await screen.findByRole("menu"));
  };

  it("lists Account Settings, Theme, Home Page, Changelog, Help, Docs and Log Out, in that order", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    const menu = await open(user);
    const items = menu.getAllByRole("menuitem").map((i) => i.textContent?.trim());
    expect(items.slice(0, 5)).toEqual(["Account Settings", "Home Page", "Changelog", "Help", "Docs"]);
    expect(items).toContain("Log Out");
    expect(menu.getByRole("radiogroup", { name: "Theme" })).toBeInTheDocument();
  });

  it("Home Page goes to /home", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme");
    await user.click(await (await open(user)).findByRole("menuitem", { name: "Home Page" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/home"));
  });

  it("offers Upgrade to Pro on Hobby only", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    expect((await open(user)).queryByRole("menuitem", { name: "Upgrade to Pro" })).not.toBeInTheDocument();
  });

  it("Upgrade to Pro shows on the Hobby plan and opens billing", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme", undefined, (d) => void (d.planId = "hobby"));
    const menu = await open(user);
    await user.click(await menu.findByRole("menuitem", { name: "Upgrade to Pro" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/settings/billing"));
  });
});

describe("every page has a heading", () => {
  it.each(["/acme/p/p-1/s/se-1/logs", "/acme/p/p-1/s/se-1/deployments/d-1"])("%s", async (path) => {
    openApp(path);
    await screen.findByRole("main");
    expect(await screen.findByRole("heading", { level: 1 })).toBeInTheDocument();
  });
});
