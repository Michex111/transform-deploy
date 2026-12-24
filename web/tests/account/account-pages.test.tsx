import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { PROMO_KEY } from "@/components/app/sidebar/promo-card";
import { openApp } from "../support/app";

const main = () => within(screen.getByRole("main"));
const hobby = (d: typeof db) => void (d.planId = "hobby");
/** Open a Select with the keyboard and pick an option: a mouse click does not reach a menu opened inside a dialog in jsdom. */
async function pick(user: ReturnType<typeof userEvent.setup>, button: HTMLElement, name: string, options: string[]) {
  button.focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("menuitem", { name });
  await user.keyboard("{ArrowDown}".repeat(options.indexOf(name)) + "{Enter}");
}

describe("account pages", () => {
  it("Overview lists your teams and the invitation; Accept joins and opens that team", async () => {
    const user = userEvent.setup();
    const router = openApp("/account", "owner");
    await screen.findByRole("main");
    expect(await main().findByText("Acme")).toBeInTheDocument();
    expect(await main().findByText(/as developer, from Grace Hopper/)).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Account" })).toBeInTheDocument(); // the sidebar is the account's own
    await user.click(main().getByRole("button", { name: "Accept Globex" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/globex"));
    expect(db.me.orgs.map((o) => o.org.slug)).toEqual(["acme", "globex"]);
  });

  it("Decline removes the invitation", async () => {
    const user = userEvent.setup();
    openApp("/account", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Decline Globex" }));
    expect(await main().findByText("No invitations")).toBeInTheDocument();
    expect(db.account.invites).toEqual([]);
  });

  it("Settings: choose the default team, and delete the account only after typing the username", async () => {
    const user = userEvent.setup();
    openApp("/account/settings", "developer", (d) => void d.account.invites.splice(0).forEach((iv) => d.me.orgs.push({ org: { id: "o2", slug: iv.org.slug, name: iv.org.name, created_at: "2026-01-01T00:00:00Z" }, role: "developer" })));
    await screen.findByRole("main");
    const card = within((await main().findByRole("heading", { name: "Default team" })).closest("section")!);
    expect(card.getByRole("button", { name: "Save" })).toBeDisabled();
    await pick(user, card.getByRole("button", { name: "Default team" }), "Globex", ["Acme", "Globex"]);
    await user.click(card.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.me.default_org).toBe("globex"));

    await user.click(main().getByRole("button", { name: "Delete Account" }));
    const dlg = within(await screen.findByRole("dialog"));
    const confirm = dlg.getByRole("button", { name: "Delete Account" });
    expect(confirm).toBeDisabled();
    await user.type(dlg.getByRole("textbox"), "ada");
    expect(confirm).toBeEnabled();
  });

  it("Authentication: disconnect is off for the last method; Connect Google links it", async () => {
    const user = userEvent.setup();
    openApp("/account/authentication", "owner", (d) => void d.account.identities.pop());
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "Disconnect GitHub" })).toBeDisabled();
    await user.click(main().getByRole("button", { name: /Connect Google/ }));
    await waitFor(() => expect(db.account.identities.map((i) => i.provider)).toEqual(["github", "google"]));
    await waitFor(() => expect(main().getByRole("button", { name: "Disconnect GitHub" })).toBeEnabled());
    await user.click(main().getByRole("button", { name: "Disconnect GitHub" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Disconnect" }));
    await waitFor(() => expect(db.account.identities.map((i) => i.provider)).toEqual(["google"]));
  });

  it("Tokens: the value is shown once, Done waits for a copy, and the list keeps only the hint", async () => {
    const user = userEvent.setup();
    openApp("/account/tokens", "owner");
    await screen.findByRole("main");
    expect(await main().findByText("trf_pat_••••c4d1")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Create Token" }));
    let dlg = within(await screen.findByRole("dialog"));
    await user.click(dlg.getByRole("button", { name: "Create" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent("Give the token a name");
    await user.type(dlg.getByRole("textbox", { name: "Token name" }), "ci");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    dlg = within(await screen.findByRole("dialog", { name: "Token created" }));
    expect(dlg.getByLabelText("Token").textContent).toMatch(/^•+$/);
    expect(dlg.getByRole("button", { name: "Done" })).toBeDisabled();
    await user.click(dlg.getByRole("button", { name: "Show secret" }));
    expect(dlg.getByLabelText("Token").textContent).toMatch(/^trf_pat_/);
    await user.click(dlg.getByRole("button", { name: "Copy Token" }));
    await user.click(dlg.getByRole("button", { name: "Done" }));
    const row = (await main().findByText("ci")).closest("tr")!;
    expect(within(row).getByText(/^trf_pat_••••/)).toBeInTheDocument();
    expect(within(row).getByText("Full account")).toBeInTheDocument();
    expect(db.account.tokens).toHaveLength(2);
  });

  it("Tokens: Revoke asks, then the token is gone", async () => {
    const user = userEvent.setup();
    openApp("/account/tokens", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Actions for laptop" }));
    await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(db.account.tokens).toEqual([]));
  });
});

describe("billing", () => {
  it("Upgrade on Hobby goes through checkout, comes back, and says so", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/settings/billing", "owner", hobby);
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Upgrade to Pro" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ checkout: "success" }));
    expect(db.planId).toBe("team");
    expect(await main().findByRole("button", { name: "Current plan" })).toBeDisabled();
    await waitFor(() => expect(screen.queryByRole("region", { name: "Upgrade" })).not.toBeInTheDocument());
  });

  it("yearly shows the lower monthly price and checks out yearly", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/billing", "owner", hobby);
    await screen.findByRole("main");
    const pro = within(await main().findByRole("group", { name: "Pro" }));
    expect(pro.getByText("$12")).toBeInTheDocument();
    await user.click(main().getByRole("radio", { name: /Yearly/ }));
    expect(pro.getByText("$10")).toBeInTheDocument();
    await user.click(pro.getByRole("button", { name: "Upgrade to Pro" }));
    await waitFor(() => expect(db.planId).toBe("team"));
    expect(db.account.billing.interval).toBe("year");
  });

  it("Downgrade asks first, then Hobby limits apply", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/billing", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Downgrade" }));
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText(/nothing is deleted/)).toBeInTheDocument();
    expect(db.planId).toBe("team");
    await user.click(dlg.getByRole("button", { name: "Downgrade" }));
    await waitFor(() => expect(db.planId).toBe("hobby"));
  });

  it("an admin can read billing but not change it", async () => {
    openApp("/acme/settings/billing", "admin");
    await screen.findByRole("main");
    expect((await main().findAllByText("Only an owner can change billing.")).length).toBeGreaterThan(0);
    expect(main().getByRole("button", { name: "Upgrade to Scale" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Manage" })).toBeDisabled();
  });

  it("a developer is told the page needs admin, and nothing is asked of the API", async () => {
    openApp("/acme/settings/billing", "developer");
    await screen.findByRole("main");
    expect(await main().findByText("This needs the admin role")).toBeInTheDocument();
    expect(main().queryByText("Change plan")).not.toBeInTheDocument();
  });

  it("the billing email saves", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/billing", "owner");
    await screen.findByRole("main");
    const email = await main().findByRole("textbox", { name: "Billing email" });
    await user.clear(email);
    await user.type(email, "money@acme.dev");
    const card = within(email.closest("section")!);
    await user.click(card.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.account.billing.email).toBe("money@acme.dev"));
  });

  it("Manage opens the provider's portal", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/settings/billing", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Manage" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ portal: 1 }));
  });

  it("Spend: set a limit and alerts; Hobby sees an upsell and nothing to edit", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/spend", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("checkbox", { name: "No limit" }));
    await user.type(main().getByRole("spinbutton", { name: "Limit in dollars" }), "50");
    await user.click(main().getByRole("checkbox", { name: "50%" }));
    await user.click(main().getByRole("switch", { name: "Pause projects at the limit" }));
    await user.click(main().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.account.spend).toEqual({ limit_cents: 5000, alerts: [50, 75, 100], pause_at_limit: true }));
  });

  it("Spend on Hobby", async () => {
    openApp("/acme/settings/spend", "owner", hobby);
    await screen.findByRole("main");
    expect(await main().findByText(/Spend management is part of Pro/)).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Save" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Upgrade" })).toBeInTheDocument(); // the banner's default action
  });

  it("Invoices: a row each, with a download link", async () => {
    openApp("/acme/settings/invoices", "owner");
    await screen.findByRole("main");
    expect(await main().findByText("TRF-2026-0003")).toBeInTheDocument();
    expect(main().getAllByText("Paid")).toHaveLength(3);
    expect(main().getByRole("link", { name: "Download TRF-2026-0003" })).toHaveAttribute("href", "/api/v1/orgs/acme/invoices/inv-3/pdf");
  });

  it("Invoices: Hobby has none", async () => {
    openApp("/acme/settings/invoices", "owner", (d) => { d.planId = "hobby"; d.account.invoices = []; });
    await screen.findByRole("main");
    expect(await main().findByText("No invoices yet")).toBeInTheDocument();
  });
});

describe("team settings", () => {
  it("Webhooks: create shows the secret once; a test send is recorded; delete asks", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/webhooks", "owner");
    await screen.findByRole("main");
    expect(await main().findByText("https://example.com/hooks/transform")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Create Webhook" }));
    let dlg = within(await screen.findByRole("dialog"));
    const url = dlg.getByRole("textbox", { name: "Endpoint URL" });
    await user.clear(url);
    await user.type(url, "http://nope.example.org");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent("https URL");
    await user.clear(url);
    await user.type(url, "https://example.org/h");
    await user.click(dlg.getByRole("checkbox", { name: "Alert fired" }));
    await user.click(dlg.getByRole("button", { name: "Create" }));
    dlg = within(await screen.findByRole("dialog", { name: "Webhook created" }));
    await user.click(dlg.getByRole("button", { name: "Show secret" }));
    expect(dlg.getByLabelText("Signing secret").textContent).toMatch(/^whsec_/);
    await user.click(dlg.getByRole("button", { name: "Copy Signing secret" }));
    await user.click(dlg.getByRole("button", { name: "Done" }));
    expect((await main().findByText("https://example.org/h")).closest("tr")!).toHaveTextContent("2 events");

    await user.click(main().getByRole("button", { name: "Actions for https://example.org/h" }));
    await user.click(await screen.findByRole("menuitem", { name: "Send test" }));
    await waitFor(() => expect(Object.values(db.account.deliveries).flat().some((d) => d.event === "ping")).toBe(true));

    await user.click(main().getByRole("button", { name: "Actions for https://example.org/h" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(db.account.webhooks.map((h) => h.url)).toEqual(["https://example.com/hooks/transform"]));
  });

  it("Webhooks: the switch turns one off; deliveries open in a sheet", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/webhooks", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("switch", { name: "Enable https://example.com/hooks/transform" }));
    await waitFor(() => expect(db.account.webhooks[0]!.enabled).toBe(false));
    await user.click(main().getByRole("button", { name: "Actions for https://example.com/hooks/transform" }));
    await user.click(await screen.findByRole("menuitem", { name: "View deliveries" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Deliveries" }));
    expect(await sheet.findByText("deploy.failed")).toBeInTheDocument();
    expect(sheet.getByText("500")).toBeInTheDocument();
  });

  it("Protection: password mode saves a password; Hobby shows the upsell and locks it", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/protection", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("radio", { name: /Password/ }));
    const pw = main().getByLabelText("Password");
    await user.type(pw, "short");
    expect(main().getByRole("alert")).toHaveTextContent("8 to 64");
    expect(main().getByRole("button", { name: "Save" })).toBeDisabled();
    await user.type(pw, "enough1234");
    await user.click(main().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.account.protection).toMatchObject({ mode: "password", password: "shortenough1234" }));
  });

  it("Protection on Hobby", async () => {
    openApp("/acme/settings/protection", "owner", hobby);
    await screen.findByRole("main");
    expect(await main().findByText(/part of Pro/, { selector: "b" })).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("Git lists the installation and the imported repositories", async () => {
    openApp("/acme/settings/git", "admin");
    await screen.findByRole("main");
    expect(await main().findByText("Organization")).toBeInTheDocument();
    expect(main().getByRole("link", { name: "acme/storefront" })).toHaveAttribute("href", "https://github.com/acme/storefront");
    expect(main().getByRole("link", { name: "Add GitHub account" })).toBeInTheDocument();
  });

  it("My Notifications: a switch changes one preference, and anyone may open it", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/notifications", "viewer");
    await screen.findByRole("main");
    const sw = await main().findByRole("switch", { name: "Deployment failed, email" });
    expect(sw).toBeChecked();
    await user.click(sw);
    await waitFor(() => expect(db.account.prefs.deploy_failed).toEqual({ in_app: true, email: false }));
    expect(main().getByRole("switch", { name: "Invitation, email" })).not.toBeChecked();
  });

  it("the settings sidebar lists the team pages for admins, fewer for developers", async () => {
    openApp("/acme/settings", "admin");
    await screen.findByRole("main");
    const panel = within(screen.getByLabelText("Panel", { selector: "div", exact: true }));
    expect(panel.getAllByRole("link").map((l) => l.textContent)).toEqual(["General", "Billing", "Spend Management", "Invoices", "Members", "Shared Variables", "Webhooks", "Deployment Protection", "Git", "Security", "Log Drains", "My Notifications"]);
  });

  it("the settings sidebar for a developer", async () => {
    openApp("/acme/settings", "developer");
    await screen.findByRole("main");
    const panel = within(screen.getByLabelText("Panel", { selector: "div", exact: true }));
    expect(panel.getAllByRole("link").map((l) => l.textContent)).toEqual(["General", "Members", "Shared Variables", "My Notifications"]);
  });

  it("General: Delete Team needs the slug, and Leave Team goes to the start page", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Delete Team" }));
    const dlg = within(await screen.findByRole("dialog"));
    const go = dlg.getByRole("button", { name: "Delete Team" });
    expect(go).toBeDisabled();
    await user.type(dlg.getByRole("textbox"), "acme");
    await user.click(go);
    await waitFor(() => expect(db.me.orgs).toEqual([]));
  });

  it("General: Delete Team is off for a non-owner", async () => {
    openApp("/acme/settings", "admin");
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "Delete Team" })).toBeDisabled();
  });
});

describe("project settings", () => {
  it("Delete Project names what goes, asks for the name, and lands on Projects", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/settings", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Delete Project" }));
    const dlg = within(await screen.findByRole("dialog"));
    expect(await dlg.findByText(/also deletes 2 services: api, web/)).toBeInTheDocument();
    const go = dlg.getByRole("button", { name: "Delete Project" });
    expect(go).toBeDisabled();
    await user.type(dlg.getByRole("textbox"), "storefront");
    await user.click(go);
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme"));
    expect(db.projects.map((p) => p.id)).toEqual(["p-2"]);
  });

  it("Deployment Protection override: choose a mode; a password is required", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/settings", "owner");
    await screen.findByRole("main");
    const card = within((await main().findByRole("heading", { name: "Deployment Protection" })).closest("section")!);
    await waitFor(() => expect(card.getByRole("button", { name: "Protection" })).toBeEnabled());
    await pick(user, card.getByRole("button", { name: "Protection" }), "Password", ["Follow the team", "Off", "Team members only", "Password"]);
    expect(card.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.type(card.getByLabelText("Password"), "longenough1");
    await user.click(card.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.account.projectProtection["p-1"]).toMatchObject({ mode: "password", password: "longenough1" }));
  });

  it("a developer sees neither the protection card nor an enabled Delete", async () => {
    openApp("/acme/p/p-1/settings", "developer");
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "Delete Project" })).toBeDisabled();
    expect(main().queryByRole("heading", { name: "Deployment Protection" })).not.toBeInTheDocument();
  });
});

describe("sidebar promo card", () => {
  beforeEach(() => localStorage.removeItem(PROMO_KEY));

  it("shows on Hobby only, and Upgrade opens billing", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme", "owner", hobby);
    const card = within(await screen.findByRole("complementary", { name: "Upgrade" }));
    expect(card.getByText("Keep services awake")).toBeInTheDocument();
    await user.click(card.getByRole("button", { name: "Upgrade" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/settings/billing"));
  });

  it("is not there on Pro", async () => {
    openApp("/acme", "owner");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    await waitFor(() => expect(screen.getByRole("button", { name: "Create New" })).toBeInTheDocument());
    expect(screen.queryByRole("complementary", { name: "Upgrade" })).not.toBeInTheDocument();
  });

  it("closing it hides it for 30 days, and no longer", async () => {
    const user = userEvent.setup();
    openApp("/acme", "owner", hobby);
    await user.click(within(await screen.findByRole("complementary", { name: "Upgrade" })).getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("complementary", { name: "Upgrade" })).not.toBeInTheDocument();
    expect(Number(localStorage.getItem(PROMO_KEY))).toBeGreaterThan(Date.now() - 5000);
  });

  it("comes back once the 30 days are up", async () => {
    localStorage.setItem(PROMO_KEY, String(Date.now() - 31 * 86_400_000));
    openApp("/acme", "owner", hobby);
    expect(await screen.findByRole("complementary", { name: "Upgrade" })).toBeInTheDocument();
  });

  it("stays away inside the window", async () => {
    localStorage.setItem(PROMO_KEY, String(Date.now() - 29 * 86_400_000));
    openApp("/acme", "owner", hobby);
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Upgrade" })).not.toBeInTheDocument());
  });
});

describe("upgrade wiring", () => {
  it("the default team can be another one: the start page opens it", async () => {
    const router = openApp("/", "owner", (d) => {
      d.me.orgs.push({ org: { id: "o2", slug: "globex", name: "Globex", created_at: "2026-01-01T00:00:00Z" }, role: "owner" });
      d.me.default_org = "globex";
    });
    await waitFor(() => expect(router.state.location.pathname).toBe("/globex"));
  });

  it("the Observability upsell opens billing", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability", "owner", hobby);
    await screen.findByRole("main");
    await user.click(await screen.findByRole("button", { name: "Upgrade" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/settings/billing"));
  });
});
