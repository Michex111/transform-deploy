import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });

describe("project settings panel", () => {
  it("opens with General, Environments and Deploy hooks", async () => {
    openApp("/acme/p/p-1/settings/environments");
    await screen.findByRole("heading", { level: 1, name: "Environments" });
    expect(panel()).not.toHaveAttribute("inert");
    expect(within(panel()).getAllByRole("link").map((a) => a.textContent)).toEqual(["General", "Environments", "Deploy hooks"]);
    expect(within(panel()).getByRole("link", { name: "Environments" })).toHaveAttribute("aria-current", "page");
    expect(within(panel()).getByRole("link", { name: "General" })).not.toHaveAttribute("aria-current");
  });
});

describe("general", () => {
  it("shows the repository details", async () => {
    openApp("/acme/p/p-1/settings");
    expect(await screen.findByRole("textbox", { name: "Repository" })).toHaveValue("acme/storefront");
    expect(screen.getByRole("textbox", { name: "Configuration file" })).toHaveValue("transform.yaml");
    expect(screen.getByRole("textbox", { name: "Project ID" })).toHaveValue("p-1");
  });

  it("archives the project after typing its name", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/settings");
    await user.click(await screen.findByRole("button", { name: "Archive Project" }));
    const dlg = await screen.findByRole("dialog", { name: "Archive storefront?" });
    const confirm = within(dlg).getByRole("button", { name: "Archive" });
    expect(confirm).toBeDisabled();
    await user.type(within(dlg).getByRole("textbox", { name: "Type storefront to confirm" }), "storefront");
    await user.click(confirm);
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme"));
    expect(db.projects.some((p) => p.id === "p-1")).toBe(false);
    await screen.findByText("docs-site");
    expect(screen.queryByText("api.storefront.acme.app")).not.toBeInTheDocument();
  });

  it("is disabled below admin", async () => {
    openApp("/acme/p/p-1/settings", "developer");
    expect(await screen.findByRole("button", { name: "Archive Project" })).toBeDisabled();
  });
});

describe("environments", () => {
  // An environment's name is shown in a pill; its branch (often the same word) in mono. Pick the pill.
  const pill = (n: string) => screen.findByText(n, { selector: "span.capitalize" });
  const rowOf = (n: string) => screen.getByText(n, { selector: "span.capitalize" }).closest("tr")!;

  it("lists environments with their branch and service count", async () => {
    openApp("/acme/p/p-1/settings/environments");
    await pill("staging");
    expect(within(rowOf("production")).getByText("main")).toBeInTheDocument();
    expect(within(rowOf("production")).getByText("2")).toBeInTheDocument(); // api and web
    expect(within(rowOf("staging")).getByText("staging", { selector: "span.font-mono" })).toBeInTheDocument();
  });

  it("adds an environment, checking the name first", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/settings/environments");
    await user.click(await screen.findByRole("button", { name: "Add Environment" }));
    const sheet = await screen.findByRole("dialog", { name: "Add Environment" });
    const save = within(sheet).getByRole("button", { name: "Save" });
    await user.type(within(sheet).getByRole("textbox", { name: "Name" }), "Bad Name");
    expect(within(sheet).getByText(/lowercase letters/)).toBeInTheDocument();
    expect(save).toBeDisabled();
    await user.clear(within(sheet).getByRole("textbox", { name: "Name" }));
    await user.type(within(sheet).getByRole("textbox", { name: "Name" }), "staging");
    await user.click(save);
    expect(await within(sheet).findByRole("alert")).toHaveTextContent("already has an environment called staging");
    await user.clear(within(sheet).getByRole("textbox", { name: "Name" }));
    await user.type(within(sheet).getByRole("textbox", { name: "Name" }), "preview");
    await user.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(await pill("preview")).toBeInTheDocument();
    expect(db.environments["p-1"]!.find((e) => e.name === "preview")?.branch).toBe("main"); // defaults to the repository's branch
  });

  it("edits an environment, sending only what changed", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/settings/environments");
    await pill("staging");
    await user.click(screen.getByRole("button", { name: "Actions for staging" }));
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
    const sheet = await screen.findByRole("dialog", { name: "Edit staging" });
    const save = within(sheet).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await user.clear(within(sheet).getByRole("textbox", { name: "Branch" }));
    await user.type(within(sheet).getByRole("textbox", { name: "Branch" }), "release");
    await user.click(within(sheet).getByRole("checkbox", { name: /Deploy on push/ }));
    await user.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(db.environments["p-1"]!.find((e) => e.name === "staging")).toMatchObject({ branch: "release", auto_deploy: false });
    expect(await screen.findByText("Held back")).toBeInTheDocument();
  });

  it("refuses to delete an environment that still runs a service, and says which", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/settings/environments");
    await pill("staging");
    await user.click(screen.getByRole("button", { name: "Actions for staging" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    const dlg = await screen.findByRole("dialog", { name: "Delete staging?" });
    await user.type(within(dlg).getByRole("textbox", { name: "Type staging to confirm" }), "staging");
    await user.click(within(dlg).getByRole("button", { name: "Delete" }));
    expect(await within(dlg).findByRole("alert")).toHaveTextContent("api still runs in staging");
    expect(db.environments["p-1"]!.some((e) => e.name === "staging")).toBe(true); // the dialog stayed open and nothing changed
  });

  it("deletes an empty environment", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/settings/environments", undefined, (d) => { d.environments["p-1"]!.push({ id: "env-preview", name: "preview", branch: "preview", auto_deploy: true }); });
    await pill("preview");
    await user.click(screen.getByRole("button", { name: "Actions for preview" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    const dlg = await screen.findByRole("dialog", { name: "Delete preview?" });
    await user.type(within(dlg).getByRole("textbox", { name: "Type preview to confirm" }), "preview");
    await user.click(within(dlg).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByText("preview", { selector: "span.capitalize" })).not.toBeInTheDocument());
  });

  it("can't be changed below admin", async () => {
    openApp("/acme/p/p-1/settings/environments", "developer");
    await pill("staging");
    expect(screen.getByRole("button", { name: "Add Environment" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: /Actions for/ })).not.toBeInTheDocument();
  });
});

describe("deploy hooks", () => {
  it("lists hooks without their addresses", async () => {
    openApp("/acme/p/p-1/settings/hooks");
    const row = (await screen.findByText("ci")).closest("tr")!;
    expect(within(row).getByText("…a1b2")).toBeInTheDocument();
    expect(within(row).getByText("production")).toBeInTheDocument();
  });

  it("creates a hook and shows its address once", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/settings/hooks");
    await user.click(await screen.findByRole("button", { name: "Create Hook" }));
    const sheet = await screen.findByRole("dialog", { name: "Create Deploy Hook" });
    await user.type(within(sheet).getByRole("textbox", { name: "Name" }), "release-bot");
    const create = within(sheet).getByRole("button", { name: "Create Hook" });
    await waitFor(() => expect(create).toBeEnabled()); // enabled once the project's environments have loaded
    await user.click(create);

    const done = await screen.findByRole("dialog", { name: "Deploy hook created" });
    expect(within(done).getByRole("status")).toHaveTextContent(/won't be shown again/);
    expect((within(done).getByRole("textbox", { name: "Hook address" }) as HTMLInputElement).value).toMatch(/^https:\/\/.+\/hooks\/deploy\//);
    await user.click(within(done).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const row = (await screen.findByText("release-bot")).closest("tr")!;
    expect(within(row).getByText(/^…/)).toBeInTheDocument();
    expect(within(row).getByText("Never")).toBeInTheDocument();
  });

  it("revokes a hook after confirming", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/settings/hooks");
    await user.click(await screen.findByRole("button", { name: "Actions for ci" }));
    await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
    const dlg = await screen.findByRole("dialog", { name: "Revoke ci?" });
    await user.click(within(dlg).getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(screen.queryByText("ci")).not.toBeInTheDocument());
    expect(await screen.findByText("No deploy hooks")).toBeInTheDocument();
  });

  it("developers can see hooks but not create them; viewers are told why", async () => {
    openApp("/acme/p/p-1/settings/hooks", "developer");
    await screen.findByText("ci");
    expect(screen.getByRole("button", { name: "Create Hook" })).toBeDisabled();
  });
  it("viewers see no hooks", async () => {
    openApp("/acme/p/p-1/settings/hooks", "viewer");
    expect(await screen.findByText("Developers and up")).toBeInTheDocument();
  });
});
