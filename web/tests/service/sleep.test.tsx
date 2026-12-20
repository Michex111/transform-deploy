import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import type { InstancesState, ServiceSettings } from "@/api/types";
import { openApp } from "../support/app";

const O = "/api/v1/orgs/acme/service-envs";
const json = async <T,>(r: Response) => (await r.json()) as T;
const instances = async (id: string) => json<InstancesState>(await mockFetch("GET", `${O}/${id}/instances`));
const settings = async (id: string) => json<{ settings: ServiceSettings["settings"] }>(await mockFetch("GET", `${O}/${id}/settings`)).catch(() => undefined);
const patch = (id: string, set: Record<string, string>) => mockFetch("PATCH", `${O}/${id}/settings`, { set });

describe("mock sleep and wake", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });

  it("the seed has one sleeping service; its instances report it, with no readings", async () => {
    const asleep = await instances("se-3");
    expect(asleep.sleep).toMatchObject({ enabled: true, after_min: 15, sleeping: true });
    expect(asleep.instances.every((i) => i.state === "sleeping" && i.cpu_pct === null && i.running_since === null)).toBe(true);
    const awake = await instances("se-1");
    expect(awake.sleep).toMatchObject({ sleeping: false, slept_at: null, wakes_24h: 3, wake_p50_ms: 41 });
    expect(awake.instances.every((i) => i.state === "running")).toBe(true);
  });

  it("a static service has no sleep state", async () => {
    expect((await instances("se-2")).instances).toEqual([]);
    expect((await instances("se-2") as { sleep?: unknown }).sleep).toBeUndefined();
  });

  it("settings list the two sleep keys with defaults", async () => {
    const s = (await settings("se-1"))!.settings;
    expect(s.find((x) => x.key === "run.sleep.enabled")).toMatchObject({ kind: "bool", value: "true", from: "default" });
    expect(s.find((x) => x.key === "run.sleep.after")).toMatchObject({ kind: "int", value: "15" });
  });

  it("wake now starts it, records the wake, and refuses when it is awake", async () => {
    const r = await mockFetch("POST", `${O}/se-3/wake`, {});
    expect(r.status).toBe(200);
    const { woke_in_ms } = await json<{ woke_in_ms: number }>(r);
    expect(woke_in_ms).toBeGreaterThanOrEqual(20);
    expect(woke_in_ms).toBeLessThan(100);
    const after = await instances("se-3");
    expect(after.sleep).toMatchObject({ sleeping: false, wakes_24h: 3 });
    expect(after.instances[0]!.state).toBe("running");
    expect(db.audit.some((a) => a.action === "service.woke")).toBe(true);
    expect((await mockFetch("POST", `${O}/se-3/wake`, {})).status).toBe(409);
    expect((await mockFetch("POST", `${O}/nope/wake`, {})).status).toBe(404);
  });

  it("wake needs the developer role and a service that is not suspended", async () => {
    setMockRole("viewer");
    expect((await mockFetch("POST", `${O}/se-3/wake`, {})).status).toBe(403);
    setMockRole("owner");
    await mockFetch("POST", `${O}/se-3/suspend`, {});
    expect(db.serviceEnvs["p-1"]!.find((e) => e.id === "se-3")!.sleeping).toBe(false); // suspending ends the sleep
    expect((await mockFetch("POST", `${O}/se-3/wake`, {})).status).toBe(409);
  });

  it("the Team plan can turn sleep off, and that wakes a sleeping service at once, without a deployment", async () => {
    const before = db.deployments["se-3"]!.length;
    const r = await patch("se-3", { "run.sleep.enabled": "false" });
    expect(r.status).toBe(200);
    expect((await json<{ push_id: string | null }>(r)).push_id).toBeNull();
    expect(db.deployments["se-3"]!.length).toBe(before);
    expect((await instances("se-3")).sleep).toMatchObject({ enabled: false, sleeping: false });
  });

  it("other settings still deploy; sleep settings alone do not", async () => {
    const r = await patch("se-1", { "run.sleep.after": "30", "run.port": "9000" });
    expect((await json<{ push_id: string | null }>(r)).push_id).not.toBeNull();
    expect((await json<{ push_id: string | null }>(await patch("se-1", { "run.sleep.after": "60" }))).push_id).toBeNull();
  });

  it("validates the values", async () => {
    expect((await patch("se-1", { "run.sleep.enabled": "maybe" })).status).toBe(422);
    expect((await patch("se-1", { "run.sleep.after": "7" })).status).toBe(422);
    expect((await patch("se-1", { "run.sleep.after": "abc" })).status).toBe(422);
    setMockRole("viewer");
    expect((await patch("se-1", { "run.sleep.after": "30" })).status).toBe(403);
  });

  it("Hobby: always on cannot be turned off, and the idle time is capped at 15 minutes", async () => {
    db.planId = "hobby";
    const off = await patch("se-1", { "run.sleep.enabled": "false" });
    expect(off.status).toBe(402);
    expect((await json<{ detail: string }>(off)).detail).toMatch(/part of Pro/);
    expect((await patch("se-1", { "run.sleep.after": "30" })).status).toBe(402);
    expect((await patch("se-1", { "run.sleep.after": "10" })).status).toBe(200);
    expect((await instances("se-1")).sleep).toMatchObject({ enabled: true, after_min: 10 });
  });

  it("a plan change shows at once: an override of false is ignored on Hobby, and a long idle time is capped", async () => {
    await patch("se-1", { "run.sleep.enabled": "false", "run.sleep.after": "60" });
    expect((await instances("se-1")).sleep).toMatchObject({ enabled: false, after_min: 60 });
    db.planId = "hobby";
    expect((await instances("se-1")).sleep).toMatchObject({ enabled: true, after_min: 15 });
  });

  it("platform limits say who may keep services awake", async () => {
    const l = async () => json<{ limits: { always_on: boolean; sleep_after_max_min: number } }>(await mockFetch("GET", "/api/v1/orgs/acme/platform-limits"));
    expect((await l()).limits).toMatchObject({ always_on: true, sleep_after_max_min: 60 });
    db.planId = "hobby";
    expect((await l()).limits).toMatchObject({ always_on: false, sleep_after_max_min: 15 });
  });

  it("serves the wake-time series", async () => {
    const r = await mockFetch("GET", "/api/v1/orgs/acme/service-envs/se-1/metrics?series=wake_p50,wake_p95,wakes");
    expect(r.status).toBe(200);
    const m = await json<{ series: { name: string; unit: string; points: number[][] }[] }>(r);
    expect(m.series.map((s) => s.name)).toEqual(["wake_p50", "wake_p95", "wakes"]);
    expect(m.series[0]!.unit).toBe("seconds");
    expect(m.series[0]!.points[0]![1]).toBeLessThan(0.1);
  });
});

describe("sleeping in the dashboard", () => {
  it("the service page says it is sleeping, and Wake now wakes it", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-3", "owner");
    const banner = (await screen.findByRole("status", { name: "Sleeping" }));
    await waitFor(() => expect(banner).toHaveTextContent(/It wakes on the next request, typically in 36 ms/)); // the figure arrives with the instances
    await user.click(within(banner).getByRole("button", { name: "Wake now" }));
    await waitFor(() => expect(screen.queryByRole("status", { name: "Sleeping" })).not.toBeInTheDocument());
    expect(db.serviceEnvs["p-1"]!.find((e) => e.id === "se-3")!.sleeping).toBe(false);
  });

  it("a viewer sees the banner without the button", async () => {
    openApp("/acme/p/p-1/s/se-3", "viewer");
    const banner = await screen.findByRole("status", { name: "Sleeping" });
    expect(within(banner).queryByRole("button", { name: "Wake now" })).not.toBeInTheDocument();
  });

  it("the project overview marks the sleeping environment", async () => {
    openApp("/acme/p/p-1", "owner");
    const row = (await screen.findByRole("link", { name: "Open api in staging" })).parentElement!;
    expect(within(row).getByText("Sleeping")).toBeInTheDocument();
    const prod = screen.getByRole("link", { name: "Open api in production" }).parentElement!;
    expect(within(prod).queryByText("Sleeping")).not.toBeInTheDocument();
  });

  it("Compute shows the sleep numbers and the sleeping instance", async () => {
    openApp("/acme/p/p-1/s/se-3/compute", "owner");
    await screen.findByRole("main");
    const card = within(await screen.findByRole("region", { name: "Sleep" }));
    expect(card.getByText("Sleeping")).toBeInTheDocument();
    expect(card.getByText("15 min idle")).toBeInTheDocument();
    expect(card.getByText("36 ms")).toBeInTheDocument();
    expect(card.getByText("2")).toBeInTheDocument(); // wakes in 24h
    expect(within(screen.getByRole("region", { name: "Instance type" })).getByText("Asleep")).toBeInTheDocument();
  });

  it("Runtime has the Sleep when idle card; saving writes the settings without a deployment", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/settings/runtime", "owner");
    await screen.findByRole("main");
    const card = within((await screen.findByRole("heading", { name: "Sleep when idle" })).closest("section")!);
    const sw = card.getByRole("switch", { name: "Sleep when idle" });
    await waitFor(() => expect(sw).toBeEnabled());
    expect(sw).toBeChecked();
    expect(card.getByRole("button", { name: "Save" })).toBeDisabled();
    const before = db.deployments["se-1"]!.length;
    await user.click(sw);
    expect(card.getByText(/The service stays awake/)).toBeInTheDocument();
    await user.click(card.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.settingOverrides["se-1"]).toMatchObject({ "run.sleep.enabled": "false" }));
    expect(db.deployments["se-1"]!.length).toBe(before);
    // the two sleep keys have this card, not a generic one
    expect(screen.queryByRole("textbox", { name: "run.sleep.after" })).not.toBeInTheDocument();
  });

  it("on Hobby the switch is locked on, with the reason, and the idle time stops at 15 minutes", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/settings/runtime", "owner", (d) => void (d.planId = "hobby"));
    await screen.findByRole("main");
    const card = within((await screen.findByRole("heading", { name: "Sleep when idle" })).closest("section")!);
    const sw = card.getByRole("switch", { name: "Sleep when idle" });
    await waitFor(() => expect(card.getByText(/Always-on is part of Pro/)).toBeInTheDocument());
    expect(sw).toBeDisabled();
    expect(sw).toBeChecked();
    const after = card.getByRole("button", { name: "Sleep after" });
    after.focus();
    await user.keyboard("{Enter}");
    const items = await screen.findAllByRole("menuitem");
    expect(items.map((i) => i.textContent)).toEqual(["5 minutes", "10 minutes", "15 minutes"]);
  });

  it("a viewer cannot change it", async () => {
    openApp("/acme/p/p-1/s/se-1/settings/runtime", "viewer");
    await screen.findByRole("main");
    const card = within((await screen.findByRole("heading", { name: "Sleep when idle" })).closest("section")!);
    await waitFor(() => expect(card.getByText("This needs the developer role.")).toBeInTheDocument());
    expect(card.getByRole("switch", { name: "Sleep when idle" })).toBeDisabled();
    expect(card.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("the Metrics page charts the wake time", async () => {
    openApp("/acme/p/p-1/s/se-1/metrics", "owner");
    await screen.findByRole("main");
    expect(await screen.findByText("Wake time")).toBeInTheDocument();
  });
});
