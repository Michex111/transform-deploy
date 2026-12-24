import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { openApp } from "../support/app";

const PATH = "/acme/p/p-1/s/se-1/logs";
const table = () => screen.findByRole("table", { name: "Runtime logs" });
const rowsOf = (t: HTMLElement) => within(t).getAllByRole("row").slice(1); // minus the header
const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });
const bins = () => [...screen.getByRole("group", { name: "Log volume" }).querySelectorAll("[data-bin]")];

describe("panel filters", () => {
  it("picks a rolling time range, shows it as a pill, and clears it", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await table();
    await user.click(within(panel()).getByRole("checkbox", { name: "Last 15 minutes" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ range: "15m" }));
    expect(screen.getByText("Last 15 minutes", { selector: "span.font-medium" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear Time filter" }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("range"));
  });

  it("picks an instance; its lines say which instance wrote them", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    const t = await table();
    await user.click(await within(panel()).findByRole("checkbox", { name: /#1 · host-2/ }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ instance: "1" }));
    expect(screen.getByRole("button", { name: "Clear Instance filter" })).toBeInTheDocument();
    await waitFor(() => expect(rowsOf(t).length).toBeGreaterThan(0));
    await user.click(rowsOf(t)[0]!);
    const sheet = await screen.findByRole("dialog", { name: "Log Line" });
    expect(within(sheet).getByText("#1")).toBeInTheDocument();
  });

  it("picks one deployment, which narrows the lines, and picking it again clears it", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    const t = await table();
    await waitFor(() => expect(rowsOf(t).length).toBeGreaterThan(100));
    const dep = within(panel()).getByRole("group", { name: "Deployment" });
    await user.click(await within(dep).findByRole("checkbox", { name: /81cbd17/ }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ deployment: "d-3" }));
    await waitFor(() => expect(rowsOf(t).length).toBeLessThanOrEqual(41)); // an older deployment has written fewer lines
    await user.click(within(dep).getByRole("checkbox", { name: /81cbd17/ }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("deployment"));
  });

  it("finds a deployment by its message", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await table();
    await user.type(within(panel()).getByRole("textbox", { name: "Find deployment" }), "search endpoint");
    const dep = within(panel()).getByRole("group", { name: "Deployment" });
    await waitFor(() => expect(within(dep).getAllByRole("checkbox")).toHaveLength(1));
  });

  it("fixes the deployment on a deployment's own Logs tab", async () => {
    openApp("/acme/p/p-1/s/se-1/deployments/d-1/logs");
    await table();
    expect(within(panel()).getByLabelText("Deployment (fixed)")).toHaveTextContent("86ea0e9");
    expect(within(panel()).queryByRole("textbox", { name: "Find deployment" })).not.toBeInTheDocument();
  });

  it("Reset clears every filter the panel set", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}?level=error&instance=0&range=1h`);
    await table();
    await user.click(within(panel()).getByRole("button", { name: "Reset" }));
    await waitFor(() => expect(router.state.location.search).toEqual({}));
  });

  it("switches the data source to build logs", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await table();
    await user.click(within(panel()).getByRole("button", { name: "Data source" }));
    const item = await screen.findByRole("menuitem", { name: /Build logs/ });
    await waitFor(() => expect(item).not.toHaveAttribute("aria-disabled")); // enabled once the service has loaded
    await user.click(item);
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/deployments/d-1"));
  });
});

describe("page", () => {
  it("opens a line in a sheet with local and UTC time, and the whole message", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    const t = await table();
    await waitFor(() => expect(rowsOf(t).length).toBeGreaterThan(0));
    await user.click(rowsOf(t)[0]!);
    const sheet = await screen.findByRole("dialog", { name: "Log Line" });
    expect(within(sheet).getByText("Time (local)")).toBeInTheDocument();
    expect(within(sheet).getByText("Time (UTC)")).toBeInTheDocument();
    expect(within(sheet).getByText("Stream")).toBeInTheDocument();
    const written: string[] = [];
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: (t: string) => { written.push(t); return Promise.resolve(); } } });
    await user.click(within(sheet).getByRole("button", { name: "Copy Message" }));
    expect(written).toHaveLength(1);
    expect(within(sheet).getByText(written[0]!)).toBeInTheDocument(); // what was copied is the message shown
    await user.click(within(sheet).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("links a line to its deployment on a deployment's Logs tab", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/deployments/d-1/logs");
    const t = await table();
    await waitFor(() => expect(rowsOf(t).length).toBeGreaterThan(0));
    await user.click(rowsOf(t)[0]!);
    const sheet = await screen.findByRole("dialog", { name: "Log Line" });
    expect(within(sheet).getByRole("link", { name: "d-1" })).toHaveAttribute("href", "/acme/p/p-1/s/se-1/deployments/d-1");
  });

  it("changes how the table is drawn and remembers it", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    const t = await table();
    await waitFor(() => expect(rowsOf(t).length).toBeGreaterThan(0));
    await user.click(screen.getByRole("button", { name: "Log settings" }));
    const sheet = await screen.findByRole("dialog", { name: "Log Settings" });
    await user.click(within(sheet).getByRole("radio", { name: "UTC" }));
    await user.click(within(sheet).getByRole("radio", { name: "Compact" }));
    await user.click(within(sheet).getByRole("radio", { name: "Cut off" }));
    expect(JSON.parse(localStorage.getItem("logs-view")!)).toEqual({ utc: true, wrap: false, dense: true });
    await user.click(within(sheet).getByRole("button", { name: "Done" }));
    expect(rowsOf(t)[0]).toHaveClass("py-0.5");
    expect(within(rowsOf(t)[0]!).getAllByRole("cell")[2]).toHaveClass("truncate");
  });

  it("loads older lines on request", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    const t = await table();
    await waitFor(() => expect(rowsOf(t).length).toBe(200));
    await user.click(screen.getByRole("button", { name: "Load older" }));
    await waitFor(() => expect(rowsOf(t).length).toBeGreaterThan(200));
    expect(rowsOf(t).length).toBeLessThanOrEqual(400);
  });

  it("follows new lines while Live is on, and stops when it is turned off", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    const t = await table();
    await waitFor(() => expect(rowsOf(t).length).toBe(200));
    const live = screen.getByRole("button", { name: /Live/ });
    expect(live).toHaveAttribute("aria-pressed", "true");
    await waitFor(() => expect(rowsOf(t).length).toBeGreaterThan(200), { timeout: 5000 });
    await user.click(live);
    expect(live).toHaveAttribute("aria-pressed", "false");
  }, 10_000);

  it("picks a time range by dragging over the histogram, and can't follow a window that has ended", async () => {
    const router = openApp(PATH);
    const t = await table();
    await waitFor(() => expect(rowsOf(t).length).toBe(200));
    const b = bins();
    fireEvent.pointerDown(b[20]!);
    fireEvent.pointerOver(b[40]!);
    fireEvent.pointerUp(b[40]!);
    await waitFor(() => expect(router.state.location.search).toHaveProperty("since"));
    expect(router.state.location.search).toHaveProperty("until");
    expect(screen.getByRole("button", { name: "Clear Time filter" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Live/ })).toBeDisabled();
    await waitFor(() => expect(rowsOf(t).length).toBeLessThan(200)); // only the lines in that window
  });

  it("says how many lines a bar holds", async () => {
    const t = openApp(PATH);
    void t;
    await table();
    await waitFor(() => expect(bins().length).toBe(80));
    fireEvent.pointerOver(bins()[10]!);
    expect(screen.getByRole("group", { name: "Log volume" }).parentElement).toHaveTextContent(/\d+ lines? · \d\d:\d\d:\d\d/);
  });

  it("jumps to the search box on /", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await table();
    await user.keyboard("/");
    expect(screen.getByRole("textbox", { name: "Search logs" })).toHaveFocus();
  });

  it("explains when nothing matches, and Reset filters clears the search", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}?q=zzzz`);
    expect(await screen.findByText("No logs match your filters")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Reset filters" }));
    await waitFor(() => expect(router.state.location.search).toEqual({}));
  });

  it("a static site has none: an old link says so and where to look instead", async () => {
    openApp("/acme/p/p-1/s/se-2/logs");
    expect(await screen.findByText("Not part of a static site")).toBeInTheDocument();
    const main = within(screen.getByRole("main"));
    expect(main.getByRole("link", { name: "Build logs" })).toHaveAttribute("href", "/acme/p/p-1/s/se-2/deployments");
    expect(main.getByRole("link", { name: "Edge requests" })).toHaveAttribute("href", "/acme/p/p-1/s/se-2/observability/edge-requests");
    expect(screen.queryByText("Filters")).not.toBeInTheDocument(); // the sidebar does not open a panel of filters for nothing
  });
});
