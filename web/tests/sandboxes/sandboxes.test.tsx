import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { nameError, parsePorts, repoError, timeLeft, type Sandbox, type Snapshot } from "@/lib/sandbox";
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

const O = "/api/v1/orgs/acme";
const main = () => within(screen.getByRole("main"));
const ready = async () => (await screen.findByRole("main"), main());
const typed = () => term.out.join("");
const json = async <T,>(r: Response) => (await r.json()) as T;
const list = async () => json<{ items: Sandbox[]; limit: number; running: number }>(await mockFetch("GET", `${O}/sandboxes`));
const make = (b: Record<string, unknown> = {}) => mockFetch("POST", `${O}/sandboxes`, { name: "try-it", ...b });

describe("sandbox helpers", () => {
  it("checks names, repositories and ports", () => {
    expect(nameError("build-1")).toBeUndefined();
    expect(nameError("")).toBeUndefined();
    expect(nameError("-x")).toMatch(/Use up to 32/);
    expect(repoError("https://github.com/acme/app")).toBeUndefined();
    expect(repoError("git@github.com:acme/app")).toMatch(/https/);
    expect(parsePorts("3000, 8080")).toEqual({ ports: [3000, 8080] });
    expect(parsePorts("")).toEqual({ ports: [] });
    expect(parsePorts("0")).toHaveProperty("error");
    expect(parsePorts("3000,3000")).toHaveProperty("error");
    expect(parsePorts("1,2,3,4,5")).toHaveProperty("error");
    expect(parsePorts("abc")).toHaveProperty("error");
  });
  it("says how long a sandbox has left", () => {
    const now = Date.parse("2026-01-01T00:00:00Z");
    expect(timeLeft({ status: "running", expires_at: "2026-01-01T00:47:30Z" }, now)).toBe("47 min");
    expect(timeLeft({ status: "running", expires_at: "2026-01-01T01:05:00Z" }, now)).toBe("1 h 5 min");
    expect(timeLeft({ status: "running", expires_at: "2025-12-31T23:00:00Z" }, now)).toBe("0 min");
    expect(timeLeft({ status: "stopped", expires_at: "2026-01-01T01:00:00Z" }, now)).toBe("Stopped");
  });
});

describe("mock sandboxes", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });

  it("starts with one running sandbox and one that timed out, and a snapshot", async () => {
    const { items, limit, running } = await list();
    expect(items.map((s) => [s.name, s.status])).toEqual([["build-check", "running"], ["agent-run", "stopped"]]);
    expect(limit).toBe(10);
    expect(running).toBe(1);
    expect((await json<{ items: Snapshot[] }>(await mockFetch("GET", `${O}/snapshots`))).items.map((s) => s.name)).toEqual(["node-ready"]);
  });

  it("creates a sandbox with defaults, ports and a repository", async () => {
    const r = await make({ ports: [3000], repo_url: "https://github.com/acme/app", ref: "dev" });
    expect(r.status).toBe(201);
    const s = await json<Sandbox>(r);
    expect([s.runtime, s.vcpu, s.memory_gb, s.timeout_min, s.status]).toEqual(["node22", 2, 4, 30, "running"]);
    expect(s.ports[0]!.url).toMatch(/^https:\/\/sb-\d+-3000\./);
    expect(s.ref).toBe("dev");
    expect(Date.parse(s.expires_at) - Date.parse(s.created_at)).toBe(30 * 60_000);
    expect((await list()).running).toBe(2);
  });

  it("makes up a name, and refuses bad input and a name that is already running", async () => {
    expect((await json<Sandbox>(await mockFetch("POST", `${O}/sandboxes`, {}))).name).toMatch(/^sbx-/);
    for (const bad of [{ name: "-x" }, { runtime: "cobol" }, { vcpu: 3 }, { memory_gb: 3 }, { vcpu: 8, memory_gb: 4 }, { timeout_min: 7 }, { repo_url: "ftp://x/y" }, { ports: [1, 1] }]) {
      expect((await make(bad)).status, JSON.stringify(bad)).toBe(400);
    }
    expect((await make({ name: "build-check" })).status).toBe(409); // running
    expect((await make({ name: "agent-run" })).status).toBe(201); // stopped ones do not hold a name
  });

  it("stops at the plan's running limit, and a stopped one frees a place", async () => {
    db.planId = "hobby";
    const r = await make();
    expect(r.status).toBe(409);
    expect((await json<{ detail: string }>(r)).detail).toMatch(/allows 1 running sandbox\./);
    await mockFetch("POST", `${O}/sandboxes/sb-1/stop`);
    expect((await make()).status).toBe(201);
  });

  it("stops, shows why, and refuses to stop twice", async () => {
    const s = await json<Sandbox>(await mockFetch("POST", `${O}/sandboxes/sb-1/stop`));
    expect([s.status, s.stopped_reason]).toEqual(["stopped", "requested"]);
    expect((await mockFetch("POST", `${O}/sandboxes/sb-1/stop`)).status).toBe(409);
    const timed = await json<Sandbox>(await mockFetch("GET", `${O}/sandboxes/sb-2`));
    expect([timed.status, timed.stopped_reason]).toEqual(["stopped", "timeout"]);
  });

  it("a running sandbox past its timeout reads as stopped", async () => {
    db.sandbox.items[0]!.expires_at = new Date(Date.now() - 1000).toISOString();
    const s = await json<Sandbox>(await mockFetch("GET", `${O}/sandboxes/sb-1`));
    expect([s.status, s.stopped_reason]).toEqual(["stopped", "timeout"]);
    expect((await list()).running).toBe(0);
  });

  it("snapshots a sandbox, starts a new one from it with its size, and deletes it", async () => {
    const r = await mockFetch("POST", `${O}/sandboxes/sb-1/snapshots`, { name: "ready" });
    expect(r.status).toBe(201);
    const snap = await json<Snapshot>(r);
    expect(snap.sandbox_name).toBe("build-check");
    const s = await json<Sandbox>(await make({ name: "from-snap", snapshot_id: snap.id }));
    expect([s.snapshot_id, s.vcpu, s.memory_gb]).toEqual([snap.id, 2, 4]);
    expect((await mockFetch("POST", `${O}/sandboxes`, { snapshot_id: "sn-nope" })).status).toBe(404);
    expect((await mockFetch("DELETE", `${O}/snapshots/${snap.id}`)).status).toBe(204);
    expect((await mockFetch("DELETE", `${O}/snapshots/${snap.id}`)).status).toBe(404);
  });

  it("deletes a sandbox and its snapshots stay", async () => {
    expect((await mockFetch("DELETE", `${O}/sandboxes/sb-2`)).status).toBe(204);
    expect((await mockFetch("GET", `${O}/sandboxes/sb-2`)).status).toBe(404);
    expect((await json<{ items: Snapshot[] }>(await mockFetch("GET", `${O}/snapshots`))).items).toHaveLength(1);
  });

  it("logs what happened, including why it stopped", async () => {
    const lines = (await json<{ items: { text: string }[] }>(await mockFetch("GET", `${O}/sandboxes/sb-2/logs`))).items.map((l) => l.text);
    expect(lines[0]).toMatch(/created: 2 vCPU, 4 GB/);
    expect(lines.at(-1)).toMatch(/timeout passed/);
  });

  it("opens a shell only in a running sandbox, and developers only", async () => {
    expect((await mockFetch("POST", `${O}/sandboxes/sb-1/shell-tickets`)).status).toBe(201);
    expect((await mockFetch("POST", `${O}/sandboxes/sb-2/shell-tickets`)).status).toBe(409);
    setMockRole("viewer");
    expect((await mockFetch("POST", `${O}/sandboxes/sb-1/shell-tickets`)).status).toBe(403);
    expect((await make()).status).toBe(403);
    expect((await mockFetch("GET", `${O}/sandboxes`)).status).toBe(200);
  });

  it("counts creations and running per bucket", async () => {
    const u = await json<{ series: { created: number; running: number }[]; sandboxes: { id: string }[] }>(await mockFetch("GET", `${O}/sandbox-usage`));
    expect(u.series).toHaveLength(24);
    expect(u.series.reduce((a, b) => a + b.created, 0)).toBeGreaterThanOrEqual(1);
    expect(Math.max(...u.series.map((b) => b.running))).toBeGreaterThanOrEqual(1);
    expect(u.sandboxes.map((s) => s.id)).toContain("sb-1");
  });
});

describe("sandboxes pages", () => {
  beforeEach(() => setMockRole("owner"));

  it("lists sandboxes with status, remaining time and how many may run", async () => {
    openApp("/acme/sandboxes");
    await screen.findByRole("main");
    expect(await (await ready()).findByText("build-check")).toBeInTheDocument();
    const row = main().getByText("build-check").closest("tr")!;
    expect(within(row).getByText("Running")).toBeInTheDocument();
    expect(within(row).getByText(/^\d+ min$/)).toBeInTheDocument();
    expect(within(main().getByText("agent-run").closest("tr")!).getAllByText("Stopped").length).toBe(2);
    expect(main().getByText("Running sandboxes: 1 of 10")).toBeInTheDocument();
  });

  it("with none, shows Get Started whose choice changes the command", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes", undefined, (d) => void (d.sandbox.items = []));
    expect(await screen.findByText("Get Started with Sandbox")).toBeInTheDocument();
    expect(main().getByText(/--repo <your repo>/)).toBeInTheDocument();
    await user.click(main().getByRole("radio", { name: /Run AI-Generated Code/ }));
    expect(await (await ready()).findByText(/--runtime python312/)).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Create Sandbox" })).toBeEnabled();
  });

  it("creates a sandbox from the sheet and opens it", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/sandboxes");
    await (await ready()).findByText("build-check");
    await user.click(main().getByRole("button", { name: "Create Sandbox" }));
    const dlg = within(await screen.findByRole("dialog", { name: "Create Sandbox" }));
    await user.type(dlg.getByLabelText("Name"), "-bad");
    await user.type(dlg.getByLabelText("Ports"), "70000");
    await user.click(dlg.getByRole("button", { name: "Create Sandbox" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent(/Ports are whole numbers|Use up to 32/);
    await user.clear(dlg.getByLabelText("Name"));
    await user.type(dlg.getByLabelText("Name"), "from-ui");
    await user.clear(dlg.getByLabelText("Ports"));
    await user.type(dlg.getByLabelText("Ports"), "3000");
    await user.click(dlg.getByRole("button", { name: "Create Sandbox" }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/sandboxes\/sb-3$/));
    expect(db.sandbox.items[0]).toMatchObject({ name: "from-ui", status: "running" });
    expect(db.sandbox.items[0]!.ports.map((p) => p.port)).toEqual([3000]);
    expect(await screen.findByRole("heading", { level: 1, name: /from-ui/ })).toBeInTheDocument();
  });

  it("disables Create when the plan's running sandboxes are in use", async () => {
    openApp("/acme/sandboxes", undefined, (d) => void (d.planId = "hobby"));
    await (await ready()).findByText("build-check");
    await waitFor(() => expect(main().getByRole("button", { name: "Create Sandbox" })).toBeDisabled());
  });

  it("stops one from its row after a confirm", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes");
    await (await ready()).findByText("build-check");
    await user.click(main().getByRole("button", { name: "Actions for build-check" }));
    await user.click(await screen.findByRole("menuitem", { name: "Stop" }));
    const dlg = within(await screen.findByRole("dialog"));
    await user.click(dlg.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(db.sandbox.items.find((s) => s.id === "sb-1")!.status).toBe("stopped"));
  });

  it("a viewer sees the list with the actions disabled", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes", "viewer");
    await (await ready()).findByText("build-check");
    expect(main().getByRole("button", { name: "Create Sandbox" })).toBeDisabled();
    await user.click(main().getByRole("button", { name: "Actions for build-check" }));
    expect(await screen.findByRole("menuitem", { name: "Snapshot" })).toHaveAttribute("aria-disabled", "true");
  });

  it("opens the detail page from a row, and its shell connects and runs a command", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/sandboxes");
    await user.click(await (await ready()).findByText("build-check"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/sandboxes/sb-1"));
    expect(await screen.findByRole("heading", { level: 1, name: /build-check/ })).toBeInTheDocument();
    const status = await screen.findByRole("status");
    await user.click(await screen.findByRole("button", { name: "Connect" }));
    await waitFor(() => expect(status).toHaveTextContent("Connected"));
    await waitFor(() => expect(typed()).toContain("Connected to sbx-sb-1"));
    act(() => term.type("pwd\r"));
    await waitFor(() => expect(typed()).toContain("/workspace\r\n"));
    await user.click(screen.getByRole("button", { name: "Disconnect" }));
    await waitFor(() => expect(status).toHaveTextContent("Disconnected"));
  });

  it("detail: Logs and Ports tabs go in the URL, and a stopped sandbox has no shell", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/sandboxes/sb-1");
    await screen.findByRole("heading", { level: 1, name: /build-check/ });
    await user.click(screen.getByRole("tab", { name: "Logs" }));
    expect(await screen.findByRole("list", { name: "Sandbox log" })).toHaveTextContent("Sandbox ready.");
    expect(router.state.location.search).toMatchObject({ tab: "logs" });
    await user.click(screen.getByRole("tab", { name: "Ports" }));
    expect(await (await ready()).findByText("https://sb-1-3000.sandbox.transform.example")).toBeInTheDocument();
    router.navigate({ to: "/acme/sandboxes/sb-2" } as never);
    expect(await screen.findByText("This sandbox is stopped")).toBeInTheDocument();
  });

  it("detail: snapshot, then stop, then delete go back to the list", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/sandboxes/sb-1");
    await screen.findByRole("heading", { level: 1, name: /build-check/ });
    await user.click(screen.getByRole("button", { name: "Snapshot" }));
    await waitFor(() => expect(db.sandbox.snapshots).toHaveLength(2));
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Stop" }));
    expect(await screen.findByText("On request")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "More sandbox actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/sandboxes"));
    expect(db.sandbox.items.some((s) => s.id === "sb-1")).toBe(false);
  });

  it("snapshots page: lists, starts a sandbox from one, and deletes", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/sandboxes/snapshots");
    expect(await (await ready()).findByText("node-ready")).toBeInTheDocument();
    expect(main().getByRole("link", { name: "agent-run" })).toHaveAttribute("href", "/acme/sandboxes/sb-2");
    await user.click(main().getByRole("button", { name: "Actions for node-ready" }));
    await user.click(await screen.findByRole("menuitem", { name: "Start sandbox from snapshot" }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/sandboxes\/sb-3$/));
    expect(db.sandbox.items[0]!.snapshot_id).toBe("sn-1");
    router.navigate({ to: "/acme/sandboxes/snapshots" } as never);
    await user.click(await (await ready()).findByRole("button", { name: "Actions for node-ready" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    expect(await (await ready()).findByText("No Snapshots Yet")).toBeInTheDocument();
  });

  it("observability shows sandboxes made and what each used, and a row opens it", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability/sandboxes");
    await screen.findByRole("heading", { level: 1, name: "Sandboxes" });
    expect(await (await ready()).findByText("Sandbox Creations")).toBeInTheDocument();
    expect(main().getByText("Running sandboxes")).toBeInTheDocument();
    await user.click(await (await ready()).findByText("build-check"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/sandboxes/sb-1"));
  });
});
