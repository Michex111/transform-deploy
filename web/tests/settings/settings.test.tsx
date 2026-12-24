import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { openApp } from "../support/app";

const base = "/acme/p/p-1/s/se-1/settings";
const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });
const card = async (title: string) => within((await screen.findByRole("heading", { name: title })).closest("section")!);

describe("service settings panel", () => {
  it("opens from the sidebar with General, Runtime, Environment and Advanced", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-1");
    await user.click(within(await screen.findByRole("navigation", { name: "Main", hidden: true })).getByRole("link", { name: "Settings" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(base));
    const p = within(panel());
    expect(p.getByRole("link", { name: "General" })).toHaveAttribute("aria-current", "page");
    await p.findByRole("link", { name: "Runtime" });
    for (const l of ["Runtime", "Environment", "Advanced"]) expect(p.getByRole("link", { name: l })).toBeInTheDocument();
    expect(p.getByRole("link", { name: "Runtime" })).toHaveAttribute("href", `${base}/runtime`);
  });
});

describe("general", () => {
  it("shows the service and the settings that are not about running", async () => {
    openApp(base);
    const svc = await card("Service");
    expect(svc.getByText("api")).toBeInTheDocument();
    expect(svc.getByText("container")).toBeInTheDocument();
    expect(svc.getByLabelText("Service environment ID")).toHaveValue("se-1");
    expect(await screen.findByRole("heading", { name: "Health Check Timeout" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Port" })).not.toBeInTheDocument();
  });
});

describe("runtime", () => {
  it("shows each run setting with where its value comes from", async () => {
    openApp(`${base}/runtime`);
    const inst = await card("Instance Count");
    expect(inst.getByLabelText("run.instances")).toHaveValue("2");
    expect(inst.getByText("transform.yaml", { selector: "span" })).toBeInTheDocument();
    expect((await card("Start Command")).getByText("Default")).toBeInTheDocument();
    for (const k of ["Instance Size", "Port"]) expect(await screen.findByRole("heading", { name: k })).toBeInTheDocument();
  });

  it("saves an override only once the value changes, then resets it", async () => {
    const user = userEvent.setup();
    openApp(`${base}/runtime`);
    const c = await card("Instance Count");
    const save = c.getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    const input = c.getByLabelText("run.instances");
    await user.clear(input);
    await user.type(input, "3");
    expect(save).toBeEnabled();
    await user.click(save);
    await waitFor(() => expect(c.getByText("Override")).toBeInTheDocument());
    expect(c.getByText("2", { selector: "code" })).toBeInTheDocument(); // what transform.yaml still says
    await waitFor(() => expect(c.getByRole("button", { name: "Save" })).toBeDisabled()); // while the request finishes it says "Working…"
    await user.click(c.getByRole("button", { name: "Reset to transform.yaml" }));
    await waitFor(() => expect(c.queryByText("Override")).not.toBeInTheDocument());
    expect(c.getByLabelText("run.instances")).toHaveValue("2");
  });

  it("an override that was already there says what the file says", async () => {
    openApp("/acme/p/p-1/s/se-3/settings/runtime");
    const c = await card("Instance Size");
    expect(c.getByText("Override")).toBeInTheDocument();
    expect(c.getByText("nano", { selector: "code" })).toBeInTheDocument();
  });

  it("a change beyond the plan is refused and nothing is saved", async () => {
    const user = userEvent.setup();
    openApp(`${base}/runtime`);
    const c = await card("Instance Count");
    const input = c.getByLabelText("run.instances");
    await user.clear(input);
    await user.type(input, "50");
    await user.click(c.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(c.getByRole("button", { name: "Save" })).toBeEnabled()); // the request ended
    expect(c.queryByText("Override")).not.toBeInTheDocument();
  });

  it("a viewer can read the values but not change them", async () => {
    openApp("/acme/p/p-1/s/se-3/settings/runtime", "viewer");
    const c = await card("Instance Size");
    expect(c.getByLabelText("run.instance_type")).toHaveAttribute("readonly");
    expect(c.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(c.queryByRole("button", { name: /Reset/ })).not.toBeInTheDocument();
  });

  it("a static site has no runtime settings", async () => {
    openApp("/acme/p/p-1/s/se-2/settings/runtime");
    expect(await screen.findByText(/no runtime settings/)).toBeInTheDocument();
  });
});

describe("environment", () => {
  it("changes the branch and turns automatic deploys off", async () => {
    const user = userEvent.setup();
    openApp(`${base}/environment`);
    const b = await card("Branch");
    expect(b.getByLabelText("Branch")).toHaveValue("main");
    await user.clear(b.getByLabelText("Branch"));
    await user.type(b.getByLabelText("Branch"), "release");
    await user.click(b.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(b.getByRole("button", { name: "Save" })).toBeDisabled());
    expect(b.getByLabelText("Branch")).toHaveValue("release");

    const a = await card("Automatic deploys");
    await user.click(a.getByRole("radio", { name: /Off/ }));
    await user.click(a.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(a.getByRole("button", { name: "Save" })).toBeDisabled());
    expect(a.getByRole("radio", { name: /Off/ })).toBeChecked();
  });

  it("is read-only below admin", async () => {
    openApp(`${base}/environment`, "developer");
    const b = await card("Branch");
    expect(b.getByLabelText("Branch")).toHaveAttribute("readonly");
    expect(b.getByRole("button", { name: "Save" })).toBeDisabled();
  });
});

describe("advanced", () => {
  it("suspends after a confirm and resumes", async () => {
    const user = userEvent.setup();
    openApp(`${base}/advanced`);
    const c = await card("Suspend service");
    await user.click(c.getByRole("button", { name: "Suspend Service" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Suspend" }));
    const r = await card("Resume service");
    await user.click(r.getByRole("button", { name: "Resume Service" }));
    await card("Suspend service");
  });

  it("a suspended service says so on its overview", async () => {
    const user = userEvent.setup();
    openApp(`${base}/advanced`);
    await user.click((await (await card("Suspend service")).getByRole("button", { name: "Suspend Service" })) as HTMLElement);
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Suspend" }));
    await card("Resume service");
    await user.click(screen.getByRole("link", { name: "Overview" }));
    expect(await screen.findByText(/This service is suspended/)).toBeInTheDocument();
  });

  it("deletes after typing the name, offers a restore, and restores", async () => {
    const user = userEvent.setup();
    openApp(`${base}/advanced`);
    const c = await card("Delete service");
    await user.click(c.getByRole("button", { name: "Delete Service" }));
    const dlg = within(await screen.findByRole("dialog"));
    const confirm = dlg.getByRole("button", { name: "Delete" });
    expect(confirm).toBeDisabled();
    await user.type(dlg.getByLabelText("Type api to confirm"), "api");
    await user.click(confirm);
    const banner = await screen.findByText(/This service is deleted/);
    expect(screen.queryByRole("heading", { name: "Delete service" })).not.toBeInTheDocument();
    await user.click(within(banner.closest("div")!).getByRole("button", { name: "Restore" }));
    await waitFor(() => expect(screen.queryByText(/This service is deleted/)).not.toBeInTheDocument());
    expect(await screen.findByRole("heading", { name: "Delete service" })).toBeInTheDocument();
  });

  it("a developer can suspend but not delete", async () => {
    openApp(`${base}/advanced`, "developer");
    expect((await card("Suspend service")).getByRole("button", { name: "Suspend Service" })).toBeEnabled();
    expect((await card("Delete service")).getByRole("button", { name: "Delete Service" })).toBeDisabled();
  });
});
