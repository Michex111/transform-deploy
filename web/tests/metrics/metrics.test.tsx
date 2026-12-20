import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { stats } from "@/lib/metrics";
import { openApp } from "../support/app";

const PATH = "/acme/p/p-1/s/se-1/metrics";
const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });
const main = () => within(screen.getByRole("main"));

describe("metrics overview", () => {
  it("shows every chart with its headline numbers, each linking to its own page", async () => {
    openApp(PATH);
    for (const t of ["CPU", "Memory", "Restarts", "Requests", "Responses", "Latency", "Network"]) {
      expect(await screen.findByRole("region", { name: t })).toBeInTheDocument();
    }
    const responses = within(screen.getByRole("region", { name: "Responses" }));
    for (const l of ["2XX", "3XX", "4XX", "5XX"]) expect(responses.getByText(l)).toBeInTheDocument();
    expect(main().getByRole("link", { name: "Open Memory" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1/metrics/memory");
  });

  it("opens the Metrics panel with the charts grouped", async () => {
    openApp(PATH);
    await screen.findByRole("region", { name: "CPU" });
    const p = within(panel());
    expect(p.getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    for (const g of ["Compute", "Traffic", "Latency", "Network"]) expect(p.getAllByText(g).length).toBeGreaterThan(0);
    expect(p.getByRole("link", { name: "Restarts" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1/metrics/restarts");
  });

  it("the range goes in the URL, and the panel's links carry it", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await screen.findByRole("region", { name: "CPU" });
    await user.click(main().getByRole("button", { name: "Time range" }));
    await user.click(await screen.findByRole("menuitem", { name: "Last 24 hours" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ range: "24h" }));
    expect(within(panel()).getByRole("link", { name: "CPU" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1/metrics/cpu?range=24h");
  });

  it("an instance narrows every chart", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await screen.findByRole("region", { name: "CPU" });
    await user.click(main().getByRole("button", { name: "Instance" }));
    await user.click(await screen.findByRole("menuitem", { name: /#1 · host-2/ }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ instance: 1 }));
    expect(await screen.findByRole("button", { name: "Instance" })).toHaveTextContent("#1 · host-2");
  });
});

describe("chart page", () => {
  it("shows one chart and a summary of min, average, p95 and max per line", async () => {
    openApp(`${PATH}/latency`);
    expect(await screen.findByRole("heading", { level: 1, name: "Latency" })).toBeInTheDocument();
    const summary = within(await screen.findByRole("region", { name: "Summary" }));
    for (const h of ["Min", "Average", "p95", "Max", "Latest"]) expect(summary.getByRole("columnheader", { name: h })).toBeInTheDocument();
    for (const l of ["p50", "p95", "p99"]) expect(summary.getByRole("rowheader", { name: l })).toBeInTheDocument();
    expect(within(summary.getByRole("rowheader", { name: "p50" }).closest("tr")!).getAllByText(/ms$/).length).toBe(5);
    expect(within(panel()).getByRole("link", { name: "Latency" })).toHaveAttribute("aria-current", "page");
  });

  it("goes back to the overview, keeping the range", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/cpu?range=6h`);
    await screen.findByRole("region", { name: "Summary" });
    await user.click(main().getByRole("link", { name: "Metrics" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(PATH));
    expect(router.state.location.search).toMatchObject({ range: "6h" });
  });

  it("says so for a chart that does not exist", async () => {
    openApp(`${PATH}/nope`);
    expect(await screen.findByText("No such chart")).toBeInTheDocument();
  });
});

describe("stats", () => {
  it("skips gaps and takes the nearest-rank p95", () => {
    const s = stats({ name: "cpu", unit: "percent", points: [[1, 10], [2, null], [3, 30], [4, 20], [5, 40]] });
    expect(s).toEqual({ min: 10, max: 40, avg: 25, p95: 40, last: 40 });
    expect(stats({ name: "cpu", unit: "percent", points: [[1, null]] })).toBeUndefined();
  });
});
