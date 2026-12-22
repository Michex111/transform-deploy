import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { openApp } from "../support/app";

describe("final comparison with Vercel", () => {
  it("filters members by name and role", async () => {
    const user = userEvent.setup();
    openApp("/acme/members");
    await screen.findByText("Alan Turing");
    const table = screen.getByRole("table");
    await user.type(screen.getByRole("textbox", { name: "Filter members" }), "grace");
    expect(within(table).getByText("Grace Hopper")).toBeInTheDocument();
    expect(within(table).queryByText("Alan Turing")).not.toBeInTheDocument();
    await user.clear(screen.getByRole("textbox", { name: "Filter members" }));
    await user.type(screen.getByRole("textbox", { name: "Filter members" }), "nobody");
    expect(await screen.findByText("No matching members")).toBeInTheDocument();
  });

  it.each([["Sandbox", "/acme/sandboxes", "Create Sandbox"], ["Store", "/acme/stores", "Browse Storage"]])("Create New opens the form for a %s", async (item, path, dialog) => {
    const user = userEvent.setup();
    const router = openApp("/acme/members");
    await user.click(await screen.findByRole("button", { name: "Create New" }));
    await user.click(await screen.findByRole("menuitem", { name: item }));
    expect(await screen.findByRole("dialog", { name: new RegExp(dialog) }, { timeout: 5000 })).toBeInTheDocument();
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("create"));
    expect(router.state.location.pathname).toBe(path);
  });

  it("links the plan card to invoices and usage", async () => {
    openApp("/acme/settings/billing");
    const main = within(await screen.findByRole("main"));
    expect(await main.findByRole("link", { name: "Invoices" })).toHaveAttribute("href", "/acme/settings/invoices");
    expect(main.getByRole("link", { name: "Usage" })).toHaveAttribute("href", "/acme/usage");
  });
});
