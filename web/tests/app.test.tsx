import { screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { UpgradeGate } from "../src/components/UpgradeGate";
import { fakeApi, FakeEventSource, me, planState, renderApp, renderWithClient, serviceEnv } from "./support/fakeApi";

beforeEach(() => {
  FakeEventSource.reset();
  vi.stubGlobal("EventSource", FakeEventSource);
});

describe("signing in", () => {
  it("asks for sign-in when the server says there is no session, and keeps the page to return to", async () => {
    fakeApi({ "GET /me": { status: 401, body: { code: "unauthenticated", detail: "sign in" } } });
    window.history.pushState({}, "", "/orgs/acme");
    renderApp("/orgs/acme");
    const link = await screen.findByRole("link", { name: /Sign in with your Transform account/ });
    expect(link).toHaveAttribute("href", `/auth/login?return_to=${encodeURIComponent("/orgs/acme")}`);
  });

  it("shows other failures as they are instead of pretending to be signed out", async () => {
    fakeApi({ "GET /me": { status: 503, body: { code: "unavailable", detail: "identity is down" } } });
    renderApp("/");
    expect(await screen.findByRole("alert")).toHaveTextContent("identity is down");
    expect(screen.queryByRole("link", { name: /Sign in/ })).toBeNull();
  });
});

describe("the home page", () => {
  it("lists the organizations and offers to create one", async () => {
    fakeApi({ "GET /me": me(), "GET /orgs": { body: { items: me().body.orgs } } });
    renderApp("/");
    expect(await screen.findByRole("link", { name: "Acme" })).toHaveAttribute("href", "/orgs/acme");
    expect(screen.getByRole("button", { name: "Create organization" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Hosts" })).toBeNull(); // not a platform admin
  });

  it("shows the hosts link only to platform administrators", async () => {
    fakeApi({ "GET /me": me({ is_platform_admin: true }), "GET /orgs": { body: { items: [] } } });
    renderApp("/");
    expect(await screen.findByRole("link", { name: "Hosts" })).toBeInTheDocument();
  });
});

describe("a service page", () => {
  const api = {
    "GET /me": me(),
    "GET /orgs": { body: { items: me().body.orgs } },
    "GET /orgs/acme/service-envs/se1": serviceEnv,
    "GET /orgs/acme/plan": planState("free", { shell: false, disk: false }),
    "GET /orgs/acme/service-envs/se1/deployments": {
      body: { items: [{ id: "d1", service_env_id: "se1", build_id: "b1", trigger: "push", status: "succeeded", sha: "0123456789abcdef", force: false, cancel_requested: false, created_at: "2026-12-17T00:00:00Z" }] },
    },
    "GET /orgs/acme/events": { body: { items: [] } },
  };

  it("builds its navigation from the registry and opens the first page", async () => {
    fakeApi(api);
    renderApp("/orgs/acme/services/se1");
    const nav = await screen.findByRole("navigation", { name: "Service" });
    expect(within(nav).getByRole("heading", { name: "Core" })).toBeInTheDocument();
    expect(within(nav).getByRole("heading", { name: "Monitor" })).toBeInTheDocument();
    expect(within(nav).queryByRole("heading", { name: "Manage" })).toBeNull(); // nothing registered there yet
    // The index redirects to the first feature: the deploys table appears.
    expect(await screen.findByText("0123456")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Deploys" })).toHaveAttribute("aria-current", "page");
  });

  it("shows live events: the list first, then the stream continues after its newest event", async () => {
    const existing = { id: 5, kind: "deploy.succeeded", actor_kind: "system", payload: {}, created_at: "2026-12-17T00:00:00Z" };
    fakeApi({ ...api, "GET /orgs/acme/events?service_env=se1&limit=100": { body: { items: [existing] } } });
    renderApp("/orgs/acme/services/se1/events");
    expect(await screen.findByText("Deployment succeeded")).toBeInTheDocument();

    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    const stream = FakeEventSource.instances[0]!;
    expect(stream.url).toBe("/api/v1/orgs/acme/events?service_env=se1&after=5");
    stream.open();
    expect(await screen.findByText("Live")).toBeInTheDocument();

    stream.emit("event", { id: 6, kind: "deploy.failed", actor_kind: "system", payload: { message: "health check failed" }, created_at: "2026-12-17T00:01:00Z" });
    expect(await screen.findByText("Deployment failed: health check failed")).toBeInTheDocument();
    // The same event delivered twice (a reconnect) is shown once.
    stream.emit("event", { id: 6, kind: "deploy.failed", actor_kind: "system", payload: { message: "health check failed" }, created_at: "2026-12-17T00:01:00Z" });
    expect(screen.getAllByText("Deployment failed: health check failed")).toHaveLength(1);
    // Garbage on the stream is ignored.
    stream.emit("event", { nonsense: true });
    expect(screen.getAllByRole("listitem").filter((li) => li.closest("ol.timeline"))).toHaveLength(2);
  });

  it("closes the stream when the page is left", async () => {
    fakeApi({ ...api, "GET /orgs/acme/events?service_env=se1&limit=100": { body: { items: [] } } });
    const { unmount } = renderApp("/orgs/acme/services/se1/events");
    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    unmount();
    expect(FakeEventSource.instances[0]!.closed).toBe(true);
  });

  it("says so when the stream cannot be kept", async () => {
    fakeApi({ ...api, "GET /orgs/acme/events?service_env=se1&limit=100": { body: { items: [] } } });
    renderApp("/orgs/acme/services/se1/events");
    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    const s = FakeEventSource.instances[0]!;
    s.close();
    s.onerror?.();
    expect(await screen.findByText(/Not live/)).toBeInTheDocument();
  });
});

describe("the plan gate", () => {
  it("shows an upgrade prompt on a plan without the feature", async () => {
    fakeApi({ "GET /orgs/acme/plan": planState("free", { shell: false, disk: false }) });
    renderWithClient(
      <UpgradeGate org="acme" feature="shell">
        <p>the shell</p>
      </UpgradeGate>,
    );
    expect(await screen.findByText(/Shell access to running services is not part of the Free plan/)).toBeInTheDocument();
    expect(screen.queryByText("the shell")).toBeNull();
  });

  it("shows the page on a plan that has it, and asks about the right feature", async () => {
    fakeApi({ "GET /orgs/acme/plan": planState("starter", { shell: true, disk: false }) });
    renderWithClient(
      <>
        <UpgradeGate org="acme" feature="shell">
          <p>the shell</p>
        </UpgradeGate>
        <UpgradeGate org="acme" feature="disk">
          <p>the disk</p>
        </UpgradeGate>
      </>,
    );
    expect(await screen.findByText("the shell")).toBeInTheDocument();
    expect(screen.queryByText("the disk")).toBeNull();
    expect(screen.getByText(/Persistent disks is not part of the Starter plan/)).toBeInTheDocument();
  });

  it("does not show the page while the plan is unknown, or when it cannot be read", async () => {
    fakeApi({ "GET /orgs/acme/plan": { status: 503, body: { code: "unavailable", detail: "try again later" } } });
    renderWithClient(
      <UpgradeGate org="acme" feature="shell">
        <p>the shell</p>
      </UpgradeGate>,
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("try again later");
    expect(screen.queryByText("the shell")).toBeNull();
  });
});
