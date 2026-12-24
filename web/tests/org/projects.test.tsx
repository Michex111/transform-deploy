import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

describe("projects page", () => {
  it("shows each project's production domain and toggles grid/list, remembering the choice", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    expect(await screen.findByText("api.storefront.acme.app")).toBeInTheDocument();
    expect(await screen.findByText("docs.acme.dev")).toBeInTheDocument();

    await user.click(screen.getByRole("radio", { name: "List view" }));
    expect(localStorage.getItem("projects-view")).toBe("list");
    expect(screen.getByRole("radio", { name: "List view" })).toBeChecked();
  });

  it("searches, and `/` focuses the search field", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await screen.findByText("api.storefront.acme.app");
    localStorage.removeItem("favorites:acme");
    await user.keyboard("/");
    expect(screen.getByRole("textbox", { name: "Search projects" })).toHaveFocus();
    await user.keyboard("docs");
    expect(screen.queryByText("storefront")).not.toBeInTheDocument();
    expect(screen.getByText("docs-site")).toBeInTheDocument();
  });

  it("hides Import Project from people who can't import", async () => {
    openApp("/acme", "developer");
    await screen.findByText("api.storefront.acme.app");
    expect(screen.queryByRole("button", { name: /Import Project/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Create New/ })).toBeInTheDocument(); // deploy and env vars are developer actions
  });
});

describe("import project", () => {
  const repos = () => screen.findByRole("listbox", { name: "Repositories" });

  it("imports a repository after showing its services, and sets the variables", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme");
    await user.click(await screen.findByRole("button", { name: /Import Project/ }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/new"));

    const list = await repos();
    // Archived repos can't be picked; imported ones link to their project.
    expect(await within(list).findByRole("option", { name: /legacy-monolith/ })).toBeDisabled();
    expect(within(list).getByRole("link", { name: /acme\/storefront/ })).toHaveAttribute("href", "/acme/p/p-1");

    await user.type(screen.getByRole("textbox", { name: "Search repositories" }), "payments");
    await user.click(within(list).getByRole("option", { name: /payments-service/ }));
    const services = await screen.findByRole("region", { name: "Services" });
    expect(await within(services).findByText("worker")).toBeInTheDocument();

    await user.click(screen.getByRole("textbox", { name: "Variable name 1" }));
    await user.paste("LOG_LEVEL=debug\nTOKEN=abc");
    expect(screen.getByRole("textbox", { name: "Variable name 2" })).toHaveValue("TOKEN");
    await user.click(screen.getByRole("button", { name: "Import and Deploy" }));

    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-3"));
    expect(await screen.findByRole("heading", { level: 1, name: "payments-service" })).toBeInTheDocument();
    for (const se of ["se-p-3-api", "se-p-3-worker"]) expect(db.env[se]!.vars.map((v) => v.key)).toEqual(["LOG_LEVEL", "TOKEN"]);
  });

  it("takes a pasted address, and says when the app can't see that repository", async () => {
    const user = userEvent.setup();
    openApp("/acme/new");
    await repos();
    const address = screen.getByRole("textbox", { name: "Repository address" });
    await user.type(address, "https://github.com/someone/else");
    await waitFor(() => expect(screen.getByRole("button", { name: "Continue" })).toBeEnabled());
    await user.click(screen.getByRole("button", { name: "Continue" }));
    expect(screen.getByRole("alert")).toHaveTextContent("someone/else isn't in this GitHub account's installation");
    await user.clear(address);
    await user.type(address, "git@github.com:acme/design-tokens.git{Enter}");
    expect(await screen.findByText(/No transform.yaml on main/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Import" })).toBeEnabled();
  });

  it("shows what is wrong with a broken configuration file", async () => {
    const user = userEvent.setup();
    openApp("/acme/new");
    await user.click(await within(await repos()).findByRole("option", { name: /mobile-app/ }));
    expect(await screen.findByText(/has errors/)).toBeInTheDocument();
    expect(screen.getByText(/must be container or static/)).toBeInTheDocument();
  });

  it("asks for a GitHub account first, then carries on", async () => {
    const user = userEvent.setup();
    openApp("/acme/new", undefined, (d) => {
      d.account.identities = d.account.identities.filter((i) => i.provider !== "github");
    });
    await user.click(await screen.findByRole("button", { name: "Connect GitHub" }));
    expect(await repos()).toBeInTheDocument();
  });

  it("explains how to connect GitHub when no installation exists", async () => {
    openApp("/acme/new", undefined, (d) => {
      d.installations = [];
    });
    expect(await screen.findByRole("link", { name: "Install the GitHub App" })).toHaveAttribute("href", "/auth/github/install?org=acme");
  });
});

describe("team home", () => {
  const names = async () => (await within(await screen.findByRole("list", { name: "Projects" })).findAllByRole("listitem")).map((li) => within(li).getAllByRole("link")[0]!.getAttribute("aria-label"));

  it("shows usage, alerts and previews beside the projects", async () => {
    openApp("/acme");
    expect(await screen.findByRole("region", { name: "Usage" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Alerts" })).toBeInTheDocument();
    const previews = screen.getByRole("region", { name: "Recent previews" });
    expect(await within(previews).findByRole("link", { name: /api · staging/ })).toBeInTheDocument();
    expect(await screen.findByText("feat: stream order status over SSE")).toBeInTheDocument();
  });

  it("sorts by name or activity, with favorites first", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await screen.findByText("api.storefront.acme.app");
    await waitFor(async () => expect(await names()).toEqual(["storefront", "docs-site"]));
    await user.click(screen.getByRole("button", { name: "Sort by" }));
    await user.click(await screen.findByRole("menuitem", { name: "Name" }));
    expect(await names()).toEqual(["docs-site", "storefront"]);
    await user.click(screen.getByRole("button", { name: "Actions for storefront" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add to favorites" }));
    expect(await names()).toEqual(["storefront", "docs-site"]);
    expect(localStorage.getItem("favorites:acme")).toContain("p-1");
  });

  it("lists what a project still needs for production", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await screen.findByText("api.storefront.acme.app");
    const rings = await screen.findAllByRole("button", { name: /Production checklist/ });
    await user.click(rings[0]!);
    expect(await screen.findByRole("link", { name: /Add a custom domain/ })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Enable Web Analytics/ })).toBeInTheDocument();
  });
});
