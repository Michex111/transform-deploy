import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { slugFor } from "@/features/org/new-team";
import { openApp } from "../support/app";

const noTeam = (path: string) => openApp(path, undefined, (d) => { d.me.orgs = []; });

describe("a new account without a team", () => {
  it("is taken from / to create one", async () => {
    const router = noTeam("/");
    expect(await screen.findByRole("heading", { name: "Create your team" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/new-team");
  });

  it("suggests the URL from the name, then opens the new team", async () => {
    const user = userEvent.setup();
    const router = noTeam("/new-team");
    await user.type(await screen.findByLabelText("Team name"), "Ada's Lab");
    expect(screen.getByLabelText("Team URL")).toHaveValue("ada-s-lab");
    await user.click(screen.getByRole("button", { name: "Create Team" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/ada-s-lab"));
  });

  it("says when the URL is taken, and checks it before sending", async () => {
    const user = userEvent.setup();
    noTeam("/new-team");
    await user.click(await screen.findByRole("button", { name: "Create Team" }));
    expect(screen.getByText("Enter a name for your team.")).toBeInTheDocument();
    await user.type(screen.getByLabelText("Team name"), "Acme");
    await user.click(screen.getByRole("button", { name: "Create Team" }));
    expect(await screen.findByText("That URL is already in use. Pick another.")).toBeInTheDocument();
  });

  it("is offered from the account page", async () => {
    noTeam("/account");
    expect(await screen.findByRole("link", { name: "Create Team" })).toHaveAttribute("href", "/new-team");
  });

  it("makes URL names that are DNS labels", () => {
    expect(slugFor("  Éclair & Co. ")).toBe("eclair-co");
    expect(slugFor("42 Robots")).toBe("robots");
    expect(slugFor("a".repeat(29) + " b")).toBe("a".repeat(29));
  });
});
