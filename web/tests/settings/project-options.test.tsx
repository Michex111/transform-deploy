import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { projectName } from "@/lib/project";
import { openApp } from "../support/app";

const P = "/acme/p/p-1/settings";
const open = async () => {
  openApp(P);
  await screen.findByRole("heading", { level: 1, name: "General" });
};

describe("service settings", () => {
  it("gives settings plain names and keeps the key", async () => {
    openApp("/acme/p/p-1/s/se-1/settings/runtime");
    expect(await screen.findByRole("heading", { name: "Instance Count" })).toBeInTheDocument();
    expect(screen.getByText("run.instances")).toBeInTheDocument();
  });
});

describe("project settings", () => {
  it("names a project, and the name is used", () => {
    expect(projectName({ full_name: "acme/shop" })).toBe("shop");
    expect(projectName({ full_name: "acme/shop", display_name: "Shop Front" })).toBe("Shop Front");
  });

  it("saves a display name and turns commit checks off", async () => {
    const user = userEvent.setup();
    await open();
    await user.type(screen.getByRole("textbox", { name: "Project name" }), "Shop Front");
    await user.click(within(screen.getByRole("textbox", { name: "Project name" }).closest("section")!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.projects[0]!.display_name).toBe("Shop Front"));
    await user.click(screen.getByRole("switch", { name: "Post a check on each commit" }));
    await waitFor(() => expect(db.projects[0]!.commit_checks).toBe(false));
  });

  it("pauses every service, then resumes them", async () => {
    const user = userEvent.setup();
    await open();
    await user.click(await screen.findByRole("button", { name: "Pause Project" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Pause" }));
    await waitFor(() => expect(db.serviceEnvs["p-1"]!.every((e) => e.suspended)).toBe(true));
    await user.click(await screen.findByRole("button", { name: "Resume Project" }));
    await waitFor(() => expect(db.serviceEnvs["p-1"]!.some((e) => e.suspended)).toBe(false));
  });

  it("makes a bypass secret that is shown once, and refuses an address range that is everything", async () => {
    const user = userEvent.setup();
    await open();
    await user.click(await screen.findByRole("button", { name: "Create Secret" }));
    expect(await screen.findByLabelText("Bypass secret")).toHaveTextContent(/^tfb_/);
    expect(await screen.findByRole("button", { name: "Replace Secret" })).toBeInTheDocument();
    const box = screen.getByRole("textbox", { name: "Trusted addresses" });
    await user.type(box, "0.0.0.0/0");
    await user.click(within(box.closest("section")!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(within(box.closest("section")!).getByRole("button", { name: "Save" })).toBeEnabled());
    expect(db.protectionExtra["p-1"]!.trusted_ips).toEqual([]); // refused
    await user.clear(box);
    await user.type(box, "203.0.113.7");
    await user.click(within(box.closest("section")!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.protectionExtra["p-1"]!.trusted_ips).toEqual(["203.0.113.7"]));
  }, 15_000);

  it("makes a shareable link for a deployment outside production", async () => {
    const user = userEvent.setup();
    await open();
    await user.click(await screen.findByRole("button", { name: "Create Link" }));
    expect(await screen.findByLabelText("Shareable link")).toHaveTextContent("api-staging.storefront.acme.app");
  });

  it("keeps the destructive actions together at the end", async () => {
    await open();
    const zone = screen.getByRole("region", { name: "Danger zone" });
    for (const name of ["Pause Project", "Archive Project", "Delete Project"]) expect(await within(zone).findByRole("button", { name })).toBeInTheDocument();
  });
});
