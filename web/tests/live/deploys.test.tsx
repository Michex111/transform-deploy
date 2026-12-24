import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { resetMock } from "@/api/mock";
import { db } from "@/api/mock/data";
import { DEPLOY_POLL } from "@/api/hooks";
import { STEP, eventListeners, startRelease } from "@/api/mock/pipeline";
import type { ApiEvent, Build, Deployment, Push } from "@/api/types";
import { Toaster } from "@/components/ui/toaster";
import { staleAfter } from "@/lib/live";
import { isMoving, pendingReleases } from "@/lib/releases";
import { followEvents } from "@/lib/stream";
import { makeRouter } from "@/router";

/** Like `openApp`, with polling on: these tests are about pages that keep themselves current. */
function openLive(path: string) {
  localStorage.setItem("mock_session", "1");
  localStorage.removeItem("mock_role");
  resetMock();
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(<QueryClientProvider client={qc}><RouterProvider router={router} /><Toaster /></QueryClientProvider>);
  return router;
}
const production = (...names: string[]) => db.serviceEnvs["p-1"]!.filter((e) => e.environment_name === "production" && names.includes(e.service_name));

const real = { ...STEP };
const poll = { ...DEPLOY_POLL };
beforeEach(() => void Object.assign(STEP, { check: 300, queue: 300, build: 3_000, deploy: 600 }));
beforeEach(() => void Object.assign(DEPLOY_POLL, { moving: 250, idle: 600 }));
afterEach(() => {
  cleanup();
  Object.assign(STEP, real);
  Object.assign(DEPLOY_POLL, poll);
});

describe("a deploy shows up by itself", () => {
  it("from the build to the live release, without a reload", async () => {
    openLive("/acme/p/p-1/s/se-2/deployments");
    await screen.findByText("fix: round cart totals to cents");
    startRelease("p-1", "production", production("web"), {});
    const user = userEvent.setup();
    // Nothing was clicked on this page: a teammate deployed. It is there while it still builds, before any deployment exists.
    await user.click(await screen.findByRole("button", { name: "Open build of f3a91c7" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Deployment in progress" }));
    expect(await sheet.findByText("Building")).toBeInTheDocument();
    expect(sheet.getByRole("button", { name: "Cancel Build" })).toBeInTheDocument();
    await waitFor(() => expect(screen.getAllByRole("link", { name: /^Open deployment/ })[0]).toHaveAttribute("href", expect.stringContaining("d-manual-1-se-2")), { timeout: 8_000 });
    const live = screen.getAllByRole("link", { name: /^Open deployment/ })[0]!.parentElement!;
    await waitFor(() => expect(within(live).getByText("Ready")).toBeInTheDocument(), { timeout: 8_000 });
  }, 40_000);

  it("a build that fails stays in the list and says why", async () => {
    const user = userEvent.setup();
    openLive("/acme/p/p-1/s/se-2/deployments");
    await screen.findByText("fix: round cart totals to cents");
    startRelease("p-1", "production", production("web"), { fails: true });
    expect(await screen.findByText("Build failed", {}, { timeout: 16_000 })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Open build of f3a91c7" }));
    const sheet = within(await screen.findByRole("dialog"));
    expect(sheet.getByRole("alert")).toHaveTextContent(/exit code 2.*still live/);
    expect(await sheet.findByText(/did not complete successfully/)).toBeInTheDocument();
  }, 30_000);

  it("says so when there was nothing to deploy", async () => {
    const user = userEvent.setup();
    openLive("/acme/p/p-1/s/se-2/deployments");
    await user.click(await screen.findByRole("button", { name: /Create New/ }));
    await user.click(await screen.findByRole("menuitem", { name: "Deployment" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Create Deployment" }));
    await waitFor(() => expect(sheet.getByRole("checkbox", { name: "web" })).toBeChecked());
    await user.type(sheet.getByRole("textbox", { name: "Commit SHA" }), "86ea0e9c1f"); // what it already runs
    await user.click(sheet.getByRole("button", { name: "Deploy" }));
    expect(await screen.findByText("Nothing to deploy", {}, { timeout: 8_000 })).toBeInTheDocument();
  }, 20_000);
});

describe("pendingReleases", () => {
  const now = Date.parse("2026-12-24T12:00:00Z");
  const at = (sec: number) => new Date(now - sec * 1000).toISOString();
  const se = { service_name: "web", environment_name: "production" };
  const push = (p: Partial<Push>): Push => ({ id: "p", seq: 1, ref: "refs/heads/main", before_sha: "", after_sha: "abc", pusher: "ada", message: "m", status: "resolved", source: "webhook", received_at: at(60), decisions: [], ...p }) as Push;
  const build = (b: Partial<Build>): Build => ({ id: "b", status: "running", ...b }) as Build;
  const decided = (outcome: "build" | "redeploy" | "skip" | "error", extra: object = {}) => [{ service: "web", environment: "production", outcome, reason: "because", build_id: outcome === "build" ? "b" : null, ...extra }];
  const states = (p: Push[], b: Build[], d: Partial<Deployment>[] = []) => pendingReleases(p, b, d as Deployment[], se, "main", now).map((r) => r.state);

  it("follows a build until it is a deployment", () => {
    expect(states([push({ status: "resolving" })], [])).toEqual(["checking"]);
    for (const [status, state] of [["queued", "queued"], ["running", "building"], ["failed", "failed"], ["canceled", "canceled"]] as const) expect(states([push({ decisions: decided("build") })], [build({ status })])).toEqual([state]);
    expect(states([push({ decisions: decided("build") })], [build({ status: "succeeded", finished_at: at(3) })])).toEqual(["starting"]);
    expect(states([push({ decisions: decided("build") })], [build({ status: "succeeded", finished_at: at(3) })], [{ build_id: "b" }])).toEqual([]);
  });
  it("keeps its place while its new build is still being read", () => {
    const steps = [[push({ status: "resolving" })], [push({ decisions: decided("build") })]].map((p) => pendingReleases(p, [], [], se, "main", now));
    expect(steps.map((r) => r.map((x) => [x.id, x.state]))).toEqual([[["p", "checking"]], [["p", "queued"]]]);
    expect(states([push({ decisions: decided("build"), received_at: at(3600) })], [])).toEqual([]);
  });
  it("leaves out other branches, other services, skips and what is long done", () => {
    expect(states([push({ status: "received", ref: "refs/heads/dev" })], [])).toEqual([]);
    expect(states([push({ status: "received", received_at: at(3600) })], [])).toEqual([]);
    expect(states([push({ decisions: decided("build", { service: "api" }) })], [build({})])).toEqual([]);
    expect(states([push({ decisions: decided("skip") })], [])).toEqual([]);
    expect(states([push({ decisions: decided("build") })], [build({ status: "succeeded", finished_at: at(3600) })])).toEqual([]);
  });
  it("shows a refusal with its reason, and one row for a build two pushes share", () => {
    expect(pendingReleases([push({ decisions: decided("error") })], [], [], se, "main", now)[0]).toMatchObject({ state: "refused", reason: "because" });
    const two = pendingReleases([push({ id: "old", received_at: at(90), decisions: decided("build") }), push({ id: "new", decisions: decided("build") })], [build({})], [], se, "main", now);
    expect(two).toHaveLength(1);
    expect(two[0]!.push.id).toBe("new");
    expect(isMoving(two[0]!)).toBe(true);
  });
});

describe("the event stream", () => {
  it("is shared: each follower hears what it asked for, and the last one to leave closes it", async () => {
    resetMock();
    const heard: string[] = [];
    const a = followEvents("acme", ["deploy.failed"], (e) => heard.push(`a:${e.kind}`));
    const b = followEvents("acme", [], (e) => heard.push(`b:${e.kind}`), "p-1");
    await waitFor(() => expect(eventListeners.size).toBe(1));
    const say = (kind: ApiEvent["kind"], project_id: string) => eventListeners.forEach((f) => f({ id: 1, kind, project_id } as ApiEvent));
    say("deploy.failed", "p-1");
    say("deploy.started", "p-1");
    say("deploy.failed", "p-2");
    expect(heard).toEqual(["a:deploy.failed", "b:deploy.failed", "b:deploy.started", "a:deploy.failed"]);
    a();
    expect(eventListeners.size).toBe(1);
    b();
    expect(eventListeners.size).toBe(0);
  });
  it("knows what each event makes out of date", () => {
    expect(staleAfter("deploy.started")).toEqual(expect.arrayContaining(["deployments", "service-envs", "pushes"]));
    expect(staleAfter("disk.full")).toEqual(["disk", "drives"]);
    expect(staleAfter("something.new")).toEqual([]);
  });
});
