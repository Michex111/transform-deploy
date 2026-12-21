import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { openApp } from "../support/app";

const rowOf = (name: string) => screen.getByText(name).closest("tr")!;

describe("members", () => {
  it("lists members; an owner changes a role", async () => {
    const user = userEvent.setup();
    openApp("/acme/members");
    await screen.findByText("Alan Turing");
    expect(within(rowOf("Alan Turing")).getByText("alan@example.com")).toBeInTheDocument();

    await user.click(within(rowOf("Alan Turing")).getByRole("button", { name: "Role of Alan Turing" }));
    await user.click(await screen.findByRole("menuitem", { name: "Admin" }));
    await waitFor(() => expect(within(rowOf("Alan Turing")).getByRole("button", { name: "Role of Alan Turing" })).toHaveTextContent("Admin"));
  });

  it("adds a member by email, and explains an unknown email", async () => {
    const user = userEvent.setup();
    openApp("/acme/members");
    await user.click(await screen.findByRole("button", { name: "Add Member" }));
    const sheet = await screen.findByRole("dialog", { name: "Add Team Member" });

    await user.type(within(sheet).getByRole("textbox", { name: "Email" }), "nobody@example.com");
    await user.click(within(sheet).getByRole("button", { name: "Add Member" }));
    expect(await within(sheet).findByRole("alert")).toHaveTextContent(/signed in to Transform yet/);

    await user.clear(within(sheet).getByRole("textbox", { name: "Email" }));
    await user.type(within(sheet).getByRole("textbox", { name: "Email" }), "linus@example.com");
    await user.click(within(sheet).getByRole("button", { name: "Add Member" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(await screen.findByText("Linus Torvalds")).toBeInTheDocument();
  });

  it("removes a member after confirming", async () => {
    const user = userEvent.setup();
    openApp("/acme/members");
    await screen.findByText("Margaret Hamilton");
    await user.click(within(rowOf("Margaret Hamilton")).getByRole("button", { name: "Actions for Margaret Hamilton" }));
    await user.click(await screen.findByRole("menuitem", { name: "Remove member" }));
    const dlg = await screen.findByRole("dialog", { name: /Remove Margaret Hamilton/ });
    await user.click(within(dlg).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(screen.queryByText("Margaret Hamilton")).not.toBeInTheDocument());
  });

  it("an admin can't change an owner, and a viewer can't change anyone", async () => {
    openApp("/acme/members", "admin");
    await screen.findByText("Ada Lovelace");
    expect(within(rowOf("Ada Lovelace")).queryByRole("button", { name: /Role of/ })).not.toBeInTheDocument();
    expect(within(rowOf("Alan Turing")).getByRole("button", { name: "Role of Alan Turing" })).toBeInTheDocument();
  });

  it("a viewer sees no emails and no controls", async () => {
    openApp("/acme/members", "viewer");
    await screen.findByText("Alan Turing");
    expect(screen.queryByText("alan@example.com")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Role of/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add Member" })).toBeDisabled();
  });
});
