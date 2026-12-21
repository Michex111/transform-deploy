import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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
  it("imports a repository and opens the new project", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme");
    await user.click(await screen.findByRole("button", { name: /Import Project/ }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/new"));
    const sheet = await screen.findByRole("dialog", { name: "Import Project" });

    const list = await within(sheet).findByRole("listbox", { name: "Repositories" });
    // Archived repos can't be picked; imported ones link to their project.
    expect(await within(list).findByRole("option", { name: /legacy-monolith/ })).toBeDisabled();
    expect(await within(list).findByRole("link", { name: /acme\/storefront/ })).toHaveAttribute("href", "/acme/p/p-1");

    const importBtn = within(sheet).getByRole("button", { name: "Import" });
    expect(importBtn).toBeDisabled();
    await user.type(within(sheet).getByRole("textbox", { name: "Search repositories" }), "payments");
    await user.click(within(list).getByRole("option", { name: /payments-service/ }));
    expect(importBtn).toBeEnabled();
    await user.click(importBtn);

    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-3"));
    expect(await screen.findByRole("heading", { level: 1, name: "payments-service" })).toBeInTheDocument();
  });

  it("closing the sheet goes back to the projects list", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/new");
    const sheet = await screen.findByRole("dialog", { name: "Import Project" });
    await user.click(within(sheet).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme"));
  });

  it("explains how to connect GitHub when no installation exists", async () => {
    openApp("/acme/new", undefined, (d) => {
      d.installations = [];
    });
    const sheet = await screen.findByRole("dialog", { name: "Import Project" });
    expect(await within(sheet).findByText("Connect GitHub")).toBeInTheDocument();
    expect(within(sheet).getByRole("link", { name: "Install the GitHub App" })).toHaveAttribute("href", "/auth/github/install?org=acme");
  });
});
