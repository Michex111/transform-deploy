import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

const PATH = "/acme/p/p-1/s/se-1/deployments";
const rows = () => screen.getAllByRole("link", { name: /Open deployment/ });
const rowMenu = (id: string) => screen.findByRole("button", { name: `Actions for deployment ${id}` });

async function loaded() {
  await screen.findByText("fix: round cart totals to cents");
}

describe("filters", () => {
  it("filters by status from the popover, with counts, in the URL, as a clearable pill", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await loaded();
    expect(rows()).toHaveLength(5);

    await user.click(screen.getByRole("button", { name: /Add Filter/ }));
    const status = await screen.findByRole("group", { name: "Status" });
    expect(within(within(status).getByRole("checkbox", { name: /Ready/ }).closest("label")!).getByText("2")).toBeInTheDocument(); // d-1 and d-3
    await user.click(within(status).getByRole("checkbox", { name: /Error/ }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ status: "failed" }));
    expect(rows()).toHaveLength(1);
    expect(screen.getByText("refactor: split orders service")).toBeInTheDocument();

    await user.click(within(status).getByRole("checkbox", { name: /Ready/ }));
    await waitFor(() => expect(rows()).toHaveLength(3));
    await user.keyboard("{Escape}");
    expect(screen.getByText("Error, Ready")).toBeInTheDocument(); // one pill for the facet, values in list order

    await user.click(screen.getByRole("button", { name: "Clear Status filter" }));
    await waitFor(() => expect(rows()).toHaveLength(5));
    expect(router.state.location.search).not.toHaveProperty("status");
  });

  it("filters by trigger", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await loaded();
    await user.click(screen.getByRole("button", { name: /Add Filter/ }));
    await user.click(await screen.findByRole("checkbox", { name: /Rollback/ }));
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(screen.getByText("5d12a70")).toBeInTheDocument();
  });

  it("searches commits by message or SHA", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await loaded();
    await user.click(screen.getByRole("button", { name: /Add Filter/ }));
    const box = await screen.findByRole("textbox", { name: "Search commits" });
    await user.type(box, "SEARCH");
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(screen.getByText("feat: add product search endpoint")).toBeInTheDocument();
    expect(router.state.location.search).toMatchObject({ q: "SEARCH" });
    await user.clear(box);
    await user.type(box, "ac6e");
    await waitFor(() => expect(screen.getByText("refactor: split orders service")).toBeInTheDocument());
    expect(rows()).toHaveLength(1);
  });

  it("says when nothing matches and clears the filters", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}?q=zzzz&status=failed`);
    expect(await screen.findByText("No deployments match")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() => expect(rows()).toHaveLength(5));
  });

  it("starts from filters in the URL", async () => {
    openApp(`${PATH}?status=failed`);
    expect(await screen.findByText("refactor: split orders service")).toBeInTheDocument();
    expect(rows()).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Clear Status filter" })).toBeInTheDocument();
  });
});

describe("row actions", () => {
  it("redeploys the running release after confirming", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await loaded();
    await user.click(await rowMenu("d-1"));
    expect(screen.queryByRole("menuitem", { name: /Rollback|Promote/ })).not.toBeInTheDocument(); // it is the current one
    await user.click(await screen.findByRole("menuitem", { name: "Redeploy" }));
    const dlg = await screen.findByRole("dialog", { name: "Redeploy 86ea0e9?" });
    await user.click(within(dlg).getByRole("button", { name: "Redeploy" }));
    await waitFor(() => expect(db.deployments["se-1"]!.some((d) => d.trigger === "manual" && d.status === "in_progress")).toBe(true));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("rolls back to an earlier deployment", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await loaded();
    await user.click(await rowMenu("d-3"));
    await user.click(await screen.findByRole("menuitem", { name: "Instant Rollback" }));
    const dlg = await screen.findByRole("dialog", { name: "Roll back to 81cbd17?" });
    await user.click(within(dlg).getByRole("button", { name: "Roll Back" }));
    await waitFor(() => expect(db.serviceEnvs["p-1"]!.find((e) => e.id === "se-1")!.deployed_sha).toBe("81cbd17f30"));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(db.deployments["se-1"]!.find((d) => d.id === "d-1")!.status).toBe("superseded");
  });

  it("offers Promote for a succeeded deployment newer than the live one", async () => {
    const user = userEvent.setup();
    openApp(PATH, undefined, (d) => {
      const se = d.serviceEnvs["p-1"]!.find((e) => e.id === "se-1")!;
      se.current_deployment_id = "d-3"; // an older release is live; d-1 is a newer one that succeeded
      se.current_build_id = "b-3";
      se.deployed_sha = "81cbd17f30";
    });
    await loaded();
    await user.click(await rowMenu("d-1"));
    expect(screen.queryByRole("menuitem", { name: "Instant Rollback" })).not.toBeInTheDocument();
    await user.click(await screen.findByRole("menuitem", { name: "Promote" }));
    const dlg = await screen.findByRole("dialog", { name: "Promote 86ea0e9?" });
    await user.click(within(dlg).getByRole("button", { name: "Promote" }));
    await waitFor(() => expect(db.serviceEnvs["p-1"]!.find((e) => e.id === "se-1")!.deployed_sha).toBe("86ea0e9c1f"));
  });

  it("cancels a deployment that is still running", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await loaded();
    await user.click(await rowMenu("d-0"));
    await user.click(await screen.findByRole("menuitem", { name: "Cancel Deployment" }));
    const dlg = await screen.findByRole("dialog", { name: "Cancel this deployment?" });
    await user.click(within(dlg).getByRole("button", { name: "Cancel Deployment" }));
    await waitFor(() => expect(db.deployments["se-1"]!.find((d) => d.id === "d-0")!.status).toBe("canceled"));
    expect(await screen.findByText("Canceled")).toBeInTheDocument();
  });

  it("explains when the deployment finished before it could be canceled", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await loaded();
    await user.click(await rowMenu("d-0"));
    await user.click(await screen.findByRole("menuitem", { name: "Cancel Deployment" }));
    const dlg = await screen.findByRole("dialog", { name: "Cancel this deployment?" });
    db.deployments["se-1"]!.find((d) => d.id === "d-0")!.status = "succeeded"; // it finished while the dialog was open
    await user.click(within(dlg).getByRole("button", { name: "Cancel Deployment" }));
    expect(await within(dlg).findByRole("alert")).toHaveTextContent("already finished");
  });

  it("offers no change to a failed deployment, but can inspect and view its source", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await loaded();
    await user.click(await rowMenu("d-2"));
    expect(await screen.findByRole("menuitem", { name: /Inspect Deployment/ })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /View Source/ })).toHaveAttribute("href", "https://github.com/acme/storefront/commit/ac6e028b77");
    for (const n of ["Redeploy", "Instant Rollback", "Promote", "Cancel Deployment"]) expect(screen.queryByRole("menuitem", { name: n })).not.toBeInTheDocument();
  });

  it("viewers can inspect but not change anything", async () => {
    const user = userEvent.setup();
    openApp(PATH, "viewer");
    await loaded();
    await user.click(await rowMenu("d-3"));
    await screen.findByRole("menuitem", { name: /Inspect Deployment/ });
    for (const n of ["Redeploy", "Instant Rollback", "Promote", "Cancel Deployment"]) expect(screen.queryByRole("menuitem", { name: n })).not.toBeInTheDocument();
  });
});

describe("page menu", () => {
  it("creates a deployment, opens environment settings and explains retention", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await loaded();
    await user.click(screen.getByRole("button", { name: "Deployment options" }));
    expect(await screen.findByRole("menuitem", { name: /Environment Settings/ })).toHaveAttribute("href", "/acme/p/p-1/settings/environments");
    await user.click(screen.getByRole("menuitem", { name: "Deployment Retention" }));
    const info = await screen.findByRole("dialog", { name: "Deployment Retention" });
    expect(await within(info).findByText(/30 days/)).toBeInTheDocument();
    expect(within(info).getByText(/Team plan/)).toBeInTheDocument();
    await user.click(within(info).getByRole("button", { name: "OK" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: "Deployment options" }));
    await user.click(await screen.findByRole("menuitem", { name: /Create Deployment/ }));
    expect(await screen.findByRole("dialog", { name: "Create Deployment" })).toBeInTheDocument();
  });

  it("hides Create Deployment from viewers", async () => {
    const user = userEvent.setup();
    openApp(PATH, "viewer");
    await loaded();
    await user.click(screen.getByRole("button", { name: "Deployment options" }));
    await screen.findByRole("menuitem", { name: /Environment Settings/ });
    expect(screen.queryByRole("menuitem", { name: /Create Deployment/ })).not.toBeInTheDocument();
  });
});
