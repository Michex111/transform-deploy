import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { changeOf } from "@/features/env/import-sheet";
import { openApp } from "../support/app";

const S = "/acme/p/p-1/s/se-1";
const h1 = (name: string) => screen.findByRole("heading", { level: 1, name });

describe("environment variables", () => {
  it("previews what a .env file changes before applying it", async () => {
    const user = userEvent.setup();
    openApp(`${S}/env`);
    await screen.findByRole("list", { name: "Environment variables" });
    await user.click(screen.getByRole("button", { name: "Import .env" }));
    await user.click(screen.getByRole("textbox", { name: ".env contents" }));
    await user.paste("LOG_LEVEL=info\nPORT=9000\nDATABASE_URL=x\nBRAND_NEW=1");
    const preview = screen.getByRole("list", { name: "Preview" });
    expect(within(preview).getByText("LOG_LEVEL").parentElement).toHaveTextContent("Same");
    expect(within(preview).getByText("PORT").parentElement).toHaveTextContent("Changes");
    expect(within(preview).getByText("DATABASE_URL").parentElement).toHaveTextContent("Replaces secret");
    expect(within(preview).getByText("BRAND_NEW").parentElement).toHaveTextContent("New");
    await user.click(screen.getByRole("button", { name: "Apply 3 changes" }));
    await waitFor(() => expect(db.env["se-1"]!.vars.some((v) => v.key === "BRAND_NEW")).toBe(true));
    // What was a secret stays one.
    expect(db.env["se-1"]!.vars.find((v) => v.key === "DATABASE_URL")!.secret).toBe(true);
  });

  it("classifies a line against what is there", () => {
    const vars = [{ key: "A", secret: false, value: "1", updated_at: "" }];
    expect([changeOf(vars, "A", "1"), changeOf(vars, "A", "2"), changeOf(vars, "B", "1")]).toEqual(["unchanged", "changed", "new"]);
  });

  it("warns that a production secret is reused, and shows who set things and what the team shares", async () => {
    openApp(`${S}/env`);
    const warning = await screen.findByRole("status", { name: "Shared secrets" });
    expect(warning).toHaveTextContent("DATABASE_URL");
    expect(warning).toHaveTextContent("also in staging");
    expect(screen.getAllByText(/by Ada Lovelace/).length).toBeGreaterThan(0);
    expect(within(screen.getByRole("region", { name: "Shared from the team" })).getByText("SENTRY_DSN")).toBeInTheDocument();
  });

  it("lists every variable of a project on one page", async () => {
    openApp("/acme/p/p-1/env");
    await h1("Environment Variables");
    expect(await screen.findByRole("link", { name: "web · production" })).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "api · staging" }).length).toBeGreaterThan(0);
    expect(screen.getByText("PUBLIC_API_URL")).toBeInTheDocument();
  });

  it("lets an admin share a variable with chosen projects", async () => {
    const user = userEvent.setup();
    openApp("/acme/settings/env");
    expect(await screen.findByText("SENTRY_DSN")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Add Variable" }));
    await user.type(screen.getByRole("textbox", { name: "Name" }), "TEAM_KEY");
    await user.type(screen.getByLabelText("Value"), "abc");
    await user.click(screen.getByRole("checkbox", { name: /acme\/docs-site/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.sharedEnv.find((v) => v.key === "TEAM_KEY")?.projects).toEqual(["p-2"]));
    expect(await screen.findByText("TEAM_KEY")).toBeInTheDocument();
  });

  it("does not offer changes to those who aren't admins", async () => {
    openApp("/acme/settings/env", "developer");
    expect(await screen.findByText("SENTRY_DSN")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add Variable" })).not.toBeInTheDocument();
  });
});

describe("domains", () => {
  it("redirects one hostname to another and back", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-2/domains");
    await user.click(await screen.findByRole("button", { name: "Actions for shop.acme.example" }));
    await user.click(await screen.findByRole("menuitem", { name: "Redirect to…" }));
    await user.click(screen.getByRole("button", { name: "Redirect" }));
    expect(await screen.findByText("Redirects to storefront.acme.app")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Actions for shop.acme.example" }));
    await user.click(await screen.findByRole("menuitem", { name: "Stop redirecting" }));
    await waitFor(() => expect(screen.queryByText(/Redirects to/)).not.toBeInTheDocument());
  });

  it("filters by status, shows other environments, and keeps a DNS failure on its row", async () => {
    const user = userEvent.setup();
    openApp(`${S}/domains`);
    await screen.findByText("api.acme.example");
    await user.click(screen.getByRole("button", { name: "Verify api.acme.example" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("_transform-challenge.api.acme.example");
    await user.click(screen.getByRole("button", { name: "Environment" }));
    await user.click(await screen.findByRole("menuitem", { name: "All environments" }));
    expect(await screen.findByText("api-staging.storefront.acme.app")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Status" }));
    await user.click(await screen.findByRole("menuitem", { name: "Waiting for DNS" }));
    expect(screen.queryByText("api-staging.storefront.acme.app")).not.toBeInTheDocument();
    expect(screen.getByText("api.acme.example")).toBeInTheDocument();
  });
});

describe("deployments", () => {
  it("filters by author and offers the current deployment's address", async () => {
    const user = userEvent.setup();
    const router = openApp(`${S}/deployments`);
    await h1("Deployments");
    await screen.findByText("fix: round cart totals to cents");
    await user.click(screen.getByRole("button", { name: "Actions for deployment d-1" }));
    expect(await screen.findByRole("menuitem", { name: "Visit" })).toHaveAttribute("href", "https://api.storefront.acme.app");
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: /Add Filter/ }));
    const authors = await screen.findByRole("group", { name: "Author" });
    await user.click(within(authors).getAllByRole("checkbox")[0]!);
    await waitFor(() => expect(router.state.location.search).toHaveProperty("author"));
  });

  it("shows a deployment's domains, checks and an ID to copy", async () => {
    const user = userEvent.setup();
    openApp(`${S}/deployments/d-1`);
    expect(await screen.findByRole("button", { name: "Share" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: /Checks/ })).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "api.storefront.acme.app" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(await screen.findByRole("menuitem", { name: "Copy ID" })).toBeInTheDocument();
  });
});
