import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { auditCsv, csvCell } from "@/lib/audit-export";
import { daily, PRODUCTS } from "@/lib/usage";
import { openApp } from "../support/app";

const h1 = (name: string) => screen.findByRole("heading", { level: 1, name });

describe("usage over time", () => {
  it("fills the days without use and adds up a day's projects", () => {
    const row = { project_id: "a", bytes_in: 0, bytes_out: 0, build_minutes: 0, instance_hours: 0, memory_gb_hours: 0 };
    const got = daily([{ ...row, day: "2026-01-02", requests: 2 }, { ...row, project_id: "b", day: "2026-01-02", requests: 3 }], PRODUCTS[0], 3, new Date("2026-01-03T12:00:00Z"));
    expect(got.map((d) => d.v)).toEqual([0, 5, 0]);
  });

  it("lists each product and opens its page", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/usage");
    const products = await screen.findByRole("list", { name: "Products" });
    expect(within(products).getAllByRole("listitem")).toHaveLength(6);
    await user.click(within(products).getByRole("link", { name: /Build Minutes/ }));
    await h1("Build Minutes");
    expect(router.state.location.pathname).toBe("/acme/usage/build-minutes");
    expect(await screen.findByRole("link", { name: "storefront" })).toBeInTheDocument();
  });
});

describe("activity and audit", () => {
  it("filters the timeline by person and names who did each thing", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/activity");
    await h1("Activity");
    await user.click(await screen.findByRole("button", { name: "Person" }));
    await user.click(await screen.findByRole("menuitem", { name: "Ada Lovelace" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ person: "u-1" }));
    expect((await screen.findAllByText("by Ada Lovelace")).length).toBeGreaterThan(0);
    expect(screen.queryByText("by Transform")).not.toBeInTheDocument();
  });

  it("writes a CSV that a spreadsheet will not run", () => {
    expect(csvCell("=HYPERLINK(1)")).toBe("'=HYPERLINK(1)");
    expect(csvCell('a,"b"')).toBe('"a,""b"""');
    const csv = auditCsv([{ id: 1, actor_kind: "user", actor_name: "Ada", action: "x.y", target_kind: "k", target_id: "1", metadata: { a: 1 }, created_at: "2026-01-01T00:00:00Z" }]);
    expect(csv.split("\n")[1]).toBe('2026-01-01T00:00:00Z,Ada,user,x.y,k,1,"{""a"":1}"');
  });

  it("offers the export and names the people in the log", async () => {
    openApp("/acme/audit");
    await h1("Audit log");
    expect((await screen.findAllByText("Ada Lovelace")).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Export CSV" })).toBeEnabled();
  });
});

describe("security", () => {
  it("requires verified commits, deletes a team token and revokes all", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/security");
    await user.click(await screen.findByRole("switch", { name: "Require verified commits" }));
    await waitFor(() => expect(db.security.verified).toBe(true));
    // A token for all of someone's teams is not the team's to delete.
    expect(screen.queryByRole("button", { name: "Delete token laptop" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Delete token ci" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(db.security.tokens.map((t) => t.id)).toEqual(["tok-2"]));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await user.click(await screen.findByRole("button", { name: "Revoke All" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Revoke All" }));
    expect(await screen.findByText("No access token reaches this team.")).toBeInTheDocument();
  });

  it("lets an admin read but not change the rules", async () => {
    openApp("/acme/settings/security", "admin");
    expect(await screen.findByRole("switch", { name: "Require verified commits" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Revoke All" })).toBeDisabled();
  });
});

describe("log drains", () => {
  it("adds a drain, shows its secret once, and removes it", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/log-drains");
    await user.click(await screen.findByRole("button", { name: "Add Drain" }));
    await user.type(screen.getByRole("textbox", { name: "Endpoint URL" }), "https://logs.example.com/in");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add Drain" }));
    expect(await screen.findByLabelText("Signing secret")).toHaveTextContent(/^whsec_/);
    await user.click(await screen.findByRole("button", { name: "Remove drain https://logs.example.com/in" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(db.logDrains).toHaveLength(0));
  });
});
