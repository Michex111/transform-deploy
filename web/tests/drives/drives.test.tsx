import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { DAEMON_STATE_LABEL, driveStatus, uptime, usedPct, type Daemon, type DriveRow } from "@/lib/drives";
import { openApp } from "../support/app";

const O = "/api/v1/orgs/acme";
const main = () => within(screen.getByRole("main"));
const ready = async () => (await screen.findByRole("main"), main());
const json = async <T,>(r: Response) => (await r.json()) as T;

describe("drive and daemon helpers", () => {
  it("names a disk's status", () => {
    expect(driveStatus({ attached: true, status: "active" })).toBe("attached");
    expect(driveStatus({ attached: false, status: "active" })).toBe("detached");
    expect(driveStatus({ attached: false, status: "removing" })).toBe("removing");
    expect(driveStatus({ attached: false, status: "removed" })).toBe("removed");
  });
  it("works out how full a disk is", () => {
    expect(usedPct({ size_bytes: 100, used_bytes: 43 })).toBe(43);
    expect(usedPct({ size_bytes: 100, used_bytes: 400 })).toBe(100);
    expect(usedPct({ size_bytes: 0, used_bytes: 5 })).toBe(0);
  });
  it("writes an uptime", () => {
    const now = Date.parse("2026-01-10T12:00:00Z");
    expect(uptime("2026-01-07T08:00:00Z", now)).toBe("3 d 4 h");
    expect(uptime("2026-01-10T06:50:00Z", now)).toBe("5 h 10 min");
    expect(uptime("2026-01-10T11:18:00Z", now)).toBe("42 min");
    expect(uptime(null, now)).toBe("");
    expect(DAEMON_STATE_LABEL.building).toBe("Deploying");
  });
});

describe("mock drives and daemons", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });

  it("lists every disk with its project and service, and the totals", async () => {
    const r = await json<{ items: DriveRow[]; provisioned_bytes: number; used_bytes: number; limit_gb: number }>(await mockFetch("GET", `${O}/disks`));
    expect(r.items.map((d) => [d.service_name, d.environment_name, d.project_name])).toEqual([["api", "production", "acme/storefront"], ["api", "staging", "acme/storefront"]]);
    expect(r.provisioned_bytes).toBe(6 * 2 ** 30);
    expect(r.limit_gb).toBe(20);
  });

  it("a deleted disk is listed but not counted", async () => {
    db.disks["se-3"]!.status = "removed";
    const r = await json<{ items: DriveRow[]; provisioned_bytes: number }>(await mockFetch("GET", `${O}/disks`));
    expect(r.items).toHaveLength(2);
    expect(r.provisioned_bytes).toBe(5 * 2 ** 30);
  });

  it("lists a project's container services only, and filters by environment", async () => {
    const all = (await json<{ items: Daemon[] }>(await mockFetch("GET", `${O}/projects/p-1/daemons`))).items;
    expect(all.map((d) => `${d.service_name}/${d.environment_name}`)).toEqual(["api/production", "api/staging"]); // the static site is not a daemon
    const one = (await json<{ items: Daemon[] }>(await mockFetch("GET", `${O}/projects/p-1/daemons?environment=staging`))).items;
    expect(one.map((d) => d.environment_name)).toEqual(["staging"]);
    expect((await json<{ items: Daemon[] }>(await mockFetch("GET", `${O}/projects/p-2/daemons`))).items).toEqual([]);
    expect((await mockFetch("GET", `${O}/projects/p-9/daemons`)).status).toBe(404);
  });

  it("shows a deploy in progress, and scaling to zero as stopped", async () => {
    const [prod, staging] = (await json<{ items: Daemon[] }>(await mockFetch("GET", `${O}/projects/p-1/daemons`))).items;
    expect([prod!.state, prod!.instances_desired, prod!.restarts]).toEqual(["building", 2, 1]);
    expect([staging!.state, staging!.instance_type]).toEqual(["running", "small"]);
  });
});

describe("drives page", () => {
  beforeEach(() => setMockRole("owner"));

  it("lists disks with a usage meter, status and totals", async () => {
    openApp("/acme/drives");
    const prod = (await (await ready()).findByText("· production")).closest("tr")!;
    expect(within(prod).getByText("Attached")).toBeInTheDocument();
    expect(within(prod).getByText("/data")).toBeInTheDocument();
    const staging = main().getByText("· staging").closest("tr")!;
    expect(within(staging).getByText("Waiting for deletion")).toBeInTheDocument();
    expect(within(staging).getByText(/^Deleted on /)).toBeInTheDocument();
    expect(main().getByText("6 GB")).toBeInTheDocument();
    expect(main().getByText("4.5 GB")).toBeInTheDocument();
  });

  it("searches and filters by status, which goes in the URL", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/drives?status=removing");
    await (await ready()).findByText("Waiting for deletion");
    expect(main().queryByText("Attached")).not.toBeInTheDocument();
    expect(router.state.location.search).toMatchObject({ status: "removing" });
    router.navigate({ to: "/acme/drives" } as never);
    await main().findByText("Attached");
    await user.type(main().getByLabelText("Search drives"), "zzz");
    expect(await main().findByText("No drives match")).toBeInTheDocument();
  });

  it("a row opens that service's Disk page", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/drives");
    await user.click(await (await ready()).findByText("· production"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/disk"));
  });

  it("says so when there are none", async () => {
    openApp("/acme/drives", undefined, (d) => void (d.disks = {}));
    expect(await (await ready()).findByText("No Drives Yet")).toBeInTheDocument();
  });
});

describe("daemons page", () => {
  beforeEach(() => setMockRole("owner"));

  it("lists the project's long-running services with status, instances, uptime and restarts", async () => {
    openApp("/acme/p/p-1/daemons");
    const prod = (await (await ready()).findByText("· production")).closest("tr")!;
    expect(within(prod).getByText("Deploying")).toBeInTheDocument();
    expect(within(prod).getByText(/^2 \/ 2/)).toBeInTheDocument();
    expect(within(prod).getByText(/^2 d \d+ h$/)).toBeInTheDocument();
    const staging = main().getByText("· staging").closest("tr")!;
    expect(within(staging).getByText("Running")).toBeInTheDocument();
    expect(main().queryByText("web")).not.toBeInTheDocument();
  });

  it("filters by environment through the URL", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/daemons");
    await (await ready()).findByText("· production");
    await user.click(main().getByRole("button", { name: "Environment" }));
    await user.click(await screen.findByRole("menuitem", { name: "staging" }));
    await waitFor(() => expect(main().queryByText("· production")).not.toBeInTheDocument());
    expect(router.state.location.search).toMatchObject({ env: "staging" });
  });

  it("a row opens the service, and a project without containers says so", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/daemons");
    await user.click(await (await ready()).findByText("· staging"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-3"));
    router.navigate({ to: "/acme/p/p-2/daemons" } as never);
    expect(await screen.findByText("No Daemons Configured")).toBeInTheDocument();
  });
});
