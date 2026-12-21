import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { openApp } from "../support/app";

// xterm needs a real canvas; stand in a terminal that records what is written and lets a test "type".
const term = vi.hoisted(() => ({ out: [] as string[], type: (_s: string) => {} }));
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 100;
    rows = 30;
    loadAddon() {}
    open() {}
    onData(cb: (s: string) => void) {
      term.type = cb;
      return { dispose() {} };
    }
    onResize() {
      return { dispose() {} };
    }
    write(d: string | Uint8Array) {
      term.out.push(typeof d === "string" ? d : new TextDecoder().decode(d));
    }
    reset() {
      term.out.length = 0;
    }
    focus() {}
    dispose() {}
  },
}));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));

const base = "/acme/p/p-1/s/se-1";
const main = () => within(screen.getByRole("main"));
const typed = () => term.out.join("");

describe("compute", () => {
  it("shows the instance type and one row per instance", async () => {
    openApp(`${base}/compute`);
    const type = within(await screen.findByRole("region", { name: "Instance type" }));
    expect(type.getByText("small")).toBeInTheDocument();
    expect(type.getByText("0.5 vCPU")).toBeInTheDocument();
    expect(type.getByText("512 MB")).toBeInTheDocument();
    expect(type.getByText("2 of 2")).toBeInTheDocument();
    const rows = await main().findAllByRole("row");
    expect(rows).toHaveLength(3); // header + 2 instances
    expect(within(rows[1]!).getByText("host-1")).toBeInTheDocument();
    expect(within(rows[1]!).getByText("running")).toBeInTheDocument();
    expect(within(rows[2]!).getByText("host-2")).toBeInTheDocument();
    expect(main().getByRole("link", { name: "Open a shell in instance 1" })).toHaveAttribute("href", `${base}/shell?instance=1`);
  });

  it("a static site has no instances", async () => {
    openApp("/acme/p/p-1/s/se-2/compute");
    expect(await screen.findByText("No instances")).toBeInTheDocument();
  });

  it("is reached from the sidebar and from the overview card", async () => {
    const user = userEvent.setup();
    const router = openApp(base);
    await user.click(await within(await screen.findByRole("region", { name: "Instances" })).findByRole("link", { name: "Open Compute" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${base}/compute`));
    expect(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Compute" })).toHaveAttribute("aria-current", "page");
  });
});

describe("disk", () => {
  it("shows how full the disk is, where it lives and a warning", async () => {
    openApp(`${base}/disk`);
    const usage = within(await screen.findByRole("region", { name: "Usage" }));
    expect(usage.getByRole("meter", { name: "Used" })).toBeInTheDocument();
    expect(usage.getByText("4.3 GB")).toBeInTheDocument();
    expect(usage.getByText("/data")).toBeInTheDocument();
    expect(usage.getByText("transform.yaml")).toBeInTheDocument();
    expect(usage.getByText("host-1")).toBeInTheDocument();
    expect(screen.getByText("The disk is nearly full")).toBeInTheDocument();
  });

  it("says how to add one when the service has none", async () => {
    openApp(`${base}/disk`, undefined, (d) => void delete d.disks["se-1"]);
    expect(await screen.findByText("This service has no disk")).toBeInTheDocument();
  });

  it("a static site has no disk", async () => {
    openApp("/acme/p/p-1/s/se-2/disk");
    expect(await screen.findByText("No disk")).toBeInTheDocument();
  });

  it("a detached disk waits for deletion; an admin can delete its data after typing the service name", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-3/disk", "admin");
    expect(await screen.findByText("The disk was detached")).toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Delete Data" }));
    const dlg = await screen.findByRole("dialog");
    const confirm = within(dlg).getByRole("button", { name: "Delete Data" });
    expect(confirm).toBeDisabled();
    await user.type(within(dlg).getByLabelText("Type api to confirm"), "api");
    await user.click(confirm);
    expect(await screen.findByText("The data is deleted")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete Data" })).not.toBeInTheDocument();
  });

  it("a developer sees the delete button but cannot use it", async () => {
    openApp("/acme/p/p-1/s/se-3/disk", "developer");
    expect(await screen.findByRole("button", { name: "Delete Data" })).toBeDisabled();
  });
});

describe("shell", () => {
  beforeEach(() => {
    term.out.length = 0;
  });

  it("connects to an instance, runs a command, and disconnects", async () => {
    const user = userEvent.setup();
    openApp(`${base}/shell`);
    const status = await screen.findByRole("status");
    expect(status).toHaveTextContent("Not connected");
    await user.click(await screen.findByRole("button", { name: "Connect" }));
    await waitFor(() => expect(status).toHaveTextContent("Connected"));
    await waitFor(() => expect(typed()).toContain("Connected to s-se-1"));
    act(() => term.type("whoami\r"));
    await waitFor(() => expect(typed()).toContain("app\r\n"));
    await user.click(screen.getByRole("button", { name: "Disconnect" }));
    await waitFor(() => expect(status).toHaveTextContent("Disconnected"));
    expect(screen.getByRole("button", { name: "Reconnect" })).toBeInTheDocument();
  });

  it("opens the instance the URL names, and exit ends the session", async () => {
    const user = userEvent.setup();
    openApp(`${base}/shell?instance=1`);
    expect(await screen.findByRole("button", { name: "Instance" })).toHaveTextContent("#1 · host-2");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await waitFor(() => expect(typed()).toContain("Connected to s-se-1-1"));
    act(() => term.type("exit\r"));
    expect(await screen.findByText(/The shell ended/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Disconnected"));
  });

  it("explains when the plan has no shells", async () => {
    openApp(`${base}/shell`, undefined, (d) => void (d.planId = "hobby"));
    expect(await screen.findByText("Shells are not part of this plan")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect" })).not.toBeInTheDocument();
  });

  it("is hidden from a viewer, who is told why", async () => {
    openApp(`${base}/shell`, "viewer");
    expect(await screen.findByText("You can't open a shell")).toBeInTheDocument();
    expect(within(screen.getByRole("navigation", { name: "Main" })).queryByRole("link", { name: "Shell" })).not.toBeInTheDocument();
  });

  it("a static site has nothing to open", async () => {
    openApp("/acme/p/p-1/s/se-2/shell");
    expect(await screen.findByText("No instances")).toBeInTheDocument();
  });
});
