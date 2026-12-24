import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

async function openCreate(user: ReturnType<typeof userEvent.setup>, item: string) {
  await user.click(await screen.findByRole("button", { name: /Create New/ }));
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("Create New menu", () => {
  const items = async (role?: "viewer" | "developer" | "admin" | "owner") => {
    const user = userEvent.setup();
    openApp("/acme", role);
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    const btn = screen.queryByRole("button", { name: /Create New/ });
    if (!btn) return null;
    await user.click(btn);
    return (await screen.findAllByRole("menuitem")).map((i) => i.textContent?.trim());
  };

  it("offers everything to admins and owners", async () => {
    expect(await items("admin")).toEqual(["Project", "Deployment", "Domain", "Environment Variable", "Sandbox", "Store", "Team Member"]);
  });
  it("offers only deployments and variables to developers", async () => {
    expect(await items("developer")).toEqual(["Deployment", "Environment Variable", "Sandbox", "Store"]);
  });
  it("is hidden from viewers", async () => {
    expect(await items("viewer")).toBeNull();
  });
});

describe("Create Deployment", () => {
  it("deploys an environment and stays with the project, which lists every service", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1");
    await openCreate(user, "Deployment");
    const sheet = await screen.findByRole("dialog", { name: "Create Deployment" });
    await waitFor(() => expect(within(sheet).getByRole("button", { name: "Environment" })).toHaveTextContent("production"));
    expect(await within(sheet).findByRole("group", { name: "Services" })).toBeInTheDocument(); // api and web share production

    await user.click(within(sheet).getByRole("button", { name: "Deploy" }));
    await waitFor(() => expect(db.releases).toHaveLength(1));
    expect(db.releases[0]!.items.map((i) => i.se)).toEqual(["se-1", "se-2"]); // no service selected means all of them
    expect(router.state.location.pathname).toBe("/acme/p/p-1"); // several: the project shows them all
  });

  it("limits the deployment to the services ticked", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1");
    await openCreate(user, "Deployment");
    const sheet = await screen.findByRole("dialog", { name: "Create Deployment" });
    await user.click(await within(sheet).findByRole("checkbox", { name: "web" }));
    await user.click(within(sheet).getByRole("button", { name: "Deploy" }));
    // The service that was deployed, not the first of the environment.
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-2/deployments"));
    expect(db.releases[0]!.items.map((i) => i.se)).toEqual(["se-2"]);
  });

  it("starts from the service the person is on", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-3/deployments");
    await openCreate(user, "Deployment");
    const sheet = await screen.findByRole("dialog", { name: "Create Deployment" });
    await waitFor(() => expect(within(sheet).getByRole("button", { name: "Environment" })).toHaveTextContent("staging"));
  });

  it("opened from a static site, it deploys that site and stays with it", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-2");
    await openCreate(user, "Deployment");
    const sheet = await screen.findByRole("dialog", { name: "Create Deployment" });
    await waitFor(() => expect(within(sheet).getByRole("checkbox", { name: "web" })).toBeChecked());
    expect(within(sheet).getByRole("checkbox", { name: "api" })).not.toBeChecked();
    await user.click(within(sheet).getByRole("button", { name: "Deploy" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-2/deployments"));
    expect(db.releases[0]!.items.map((i) => i.se)).toEqual(["se-2"]);
  });
});

describe("Add Domain", () => {
  it("claims a hostname, shows the DNS records, and verifies on a later try", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/deployments");
    await openCreate(user, "Domain");
    const sheet = await screen.findByRole("dialog", { name: "Add Domain" });
    const add = within(sheet).getByRole("button", { name: "Add Domain" });
    await user.type(within(sheet).getByRole("textbox", { name: "Domain" }), "not a host");
    expect(add).toBeDisabled();
    await user.clear(within(sheet).getByRole("textbox", { name: "Domain" }));
    await user.type(within(sheet).getByRole("textbox", { name: "Domain" }), "shop.example.org");
    await user.click(add);

    const verifying = await screen.findByRole("dialog", { name: "Verify shop.example.org" });
    expect(within(verifying).getByText("_transform-challenge.shop.example.org")).toBeInTheDocument();
    expect(within(verifying).getByText("edge.transform.example")).toBeInTheDocument();

    await user.click(within(verifying).getByRole("button", { name: "Verify" }));
    expect(await within(verifying).findByRole("alert")).toHaveTextContent(/TXT record .* was not found/);
    await user.click(within(verifying).getByRole("button", { name: "Verify" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(db.domains["se-1"]!.find((d) => d.hostname === "shop.example.org")?.verified).toBe(true);
  });

  it("shows why a hostname can't be claimed", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/deployments");
    await openCreate(user, "Domain");
    const sheet = await screen.findByRole("dialog", { name: "Add Domain" });
    await user.type(within(sheet).getByRole("textbox", { name: "Domain" }), "shop.acme.example");
    await user.click(within(sheet).getByRole("button", { name: "Add Domain" }));
    expect(await within(sheet).findByRole("alert")).toHaveTextContent("already in use");
  });
});

describe("Add Environment Variable", () => {
  it("saves a secret without keeping its value readable", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/deployments");
    await openCreate(user, "Environment Variable");
    const sheet = await screen.findByRole("dialog", { name: "Add Environment Variable" });
    const save = within(sheet).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();

    await user.type(within(sheet).getByRole("textbox", { name: "Key" }), "1BAD");
    expect(within(sheet).getByText(/don't start with a digit/)).toBeInTheDocument();
    expect(save).toBeDisabled();
    await user.clear(within(sheet).getByRole("textbox", { name: "Key" }));
    await user.type(within(sheet).getByRole("textbox", { name: "Key" }), "API_TOKEN");
    await user.type(within(sheet).getByLabelText("Value"), "s3cret");
    await user.click(save);

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const saved = db.env["se-1"]!.vars.find((v) => v.key === "API_TOKEN");
    expect(saved).toMatchObject({ secret: true, value: null });
    expect(db.env["se-1"]!.version).toBe(5);
  });

  it("saves a config value readable, and splits pasted .env text into several variables", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/deployments");
    await openCreate(user, "Environment Variable");
    const sheet = await screen.findByRole("dialog", { name: "Add Environment Variable" });
    await user.click(within(sheet).getByRole("radio", { name: /Config/ }));
    await user.click(within(sheet).getByRole("textbox", { name: "Key" }));
    await user.paste("FEATURE_X=on\nREGION=eu\n# comment\n");
    expect(await within(sheet).findByText("2 variables from .env")).toBeInTheDocument();
    await user.click(within(sheet).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(db.env["se-1"]!.vars.filter((v) => ["FEATURE_X", "REGION"].includes(v.key)).map((v) => v.value).sort()).toEqual(["eu", "on"]);
  });

  it("a single pasted KEY=value fills the two fields", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/deployments");
    await openCreate(user, "Environment Variable");
    const sheet = await screen.findByRole("dialog", { name: "Add Environment Variable" });
    await user.click(within(sheet).getByRole("textbox", { name: "Key" }));
    await user.paste("REGION=eu");
    expect(within(sheet).getByRole("textbox", { name: "Key" })).toHaveValue("REGION");
    expect(within(sheet).getByLabelText("Value")).toHaveValue("eu");
  });
});

describe("mock role switcher", () => {
  it("switches the role in the account menu, and the app follows", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    expect(screen.getByRole("button", { name: /Import Project/ })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Account menu" }));
    const group = await screen.findByRole("radiogroup", { name: "Mock role" });
    await user.click(within(group).getByRole("radio", { name: "Viewer" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: /Import Project/ })).not.toBeInTheDocument());
    expect(screen.queryByRole("button", { name: /Create New/ })).not.toBeInTheDocument();
    expect(localStorage.getItem("mock_role")).toBe("viewer");
  });
});
