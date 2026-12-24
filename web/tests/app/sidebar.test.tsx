import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { makeRouter } from "@/router";
import { setOsDark } from "../support/setup";

function open(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, refetchInterval: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}
const mainNav = () => screen.getByRole("navigation", { name: "Main", hidden: true });
const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });

beforeEach(() => {
  localStorage.setItem("mock_session", "1");
  localStorage.removeItem("theme");
  document.documentElement.className = "dark";
});

describe("sidebar", () => {
  it("lists the pages of the scope in the URL", async () => {
    open("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    expect(within(mainNav()).getAllByRole("link").map((a) => a.textContent)).toEqual(["Projects", "Activity", "Observability", "Storage", "Sandboxes", "Drives", "Members", "Usage", "Audit log", "Settings"]);
  });

  it("drills into the Logs panel on the logs page, and Back returns to the list without changing the URL", async () => {
    const user = userEvent.setup();
    const router = open("/acme/p/p-1/s/se-1/logs");
    await screen.findByRole("table", { name: "Runtime logs" });

    // The panel is showing: the root list is inert, the panel has the filters.
    expect(mainNav()).toHaveAttribute("inert");
    expect(panel()).not.toHaveAttribute("inert");
    expect(within(panel()).getByText("Filters")).toBeInTheDocument();

    // Back: the list shows, Logs is still the current page (with its chevron), the URL is unchanged.
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(mainNav()).not.toHaveAttribute("inert");
    expect(panel()).toHaveAttribute("inert");
    const logsRow = await within(mainNav()).findByRole("link", { name: "Logs" });
    expect(logsRow).toHaveAttribute("aria-current", "page");
    expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/logs");

    // Clicking the row slides the panel back in.
    await user.click(logsRow);
    expect(panel()).not.toHaveAttribute("inert");
  });

  it("filters set in the panel live in the URL and narrow the log table", async () => {
    const user = userEvent.setup();
    const router = open("/acme/p/p-1/s/se-1/logs");
    const table = await screen.findByRole("table", { name: "Runtime logs" });
    await waitFor(() => expect(within(table).getAllByRole("row").length).toBeGreaterThan(5));
    const before = within(table).getAllByRole("row").length;

    await user.click(within(panel()).getByRole("checkbox", { name: /Error/ }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ level: "error" }));
    const rows = within(table).getAllByRole("row").slice(1); // drop the header row
    expect(rows.length).toBeGreaterThan(0);
    expect(rows.length).toBeLessThan(before);
    for (const r of rows) expect(r).toHaveTextContent(/ERROR/);

    await user.click(within(panel()).getByRole("button", { name: "Reset" }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("level"));
  });
});

describe("top bar switchers", () => {
  it("switches project and service, and clearing goes one level up", async () => {
    const user = userEvent.setup();
    const router = open("/acme/p/p-1/s/se-1/deployments");
    await screen.findByRole("heading", { level: 1, name: "Deployments" });

    // Service: keeps the section.
    await user.click(await screen.findByRole("button", { name: "Switch find service…" }));
    await user.click(await screen.findByRole("option", { name: /api · staging/ }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-3/deployments"));

    // Clear the service → the project overview; clear the project → the org.
    await user.click(screen.getByRole("button", { name: "Clear find service…" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1"));
    await user.click(screen.getByRole("button", { name: "Clear find project…" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme"));
  });

  it("searches the switcher list", async () => {
    const user = userEvent.setup();
    open("/acme/p/p-1");
    await screen.findByRole("heading", { level: 1, name: "storefront" });
    await user.click(screen.getByRole("button", { name: "Switch find project…" }));
    await user.type(await screen.findByPlaceholderText("Find project…"), "docs");
    expect(screen.getAllByRole("option")).toHaveLength(1);
    expect(screen.getByRole("option", { name: /docs-site/ })).toBeInTheDocument();
  });
});

describe("account menu theme", () => {
  it("offers system, light and dark; system follows the OS", async () => {
    const user = userEvent.setup();
    open("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    await user.click(screen.getByRole("button", { name: "Account menu" }));
    const group = await screen.findByRole("radiogroup", { name: "Theme" });

    await user.click(within(group).getByRole("radio", { name: "Light" }));
    expect(document.documentElement).toHaveClass("light");
    expect(localStorage.getItem("theme")).toBe("light");

    setOsDark(true);
    await user.click(within(group).getByRole("radio", { name: "System" }));
    expect(localStorage.getItem("theme")).toBeNull();
    expect(document.documentElement).toHaveClass("dark");
    setOsDark(false);
    expect(document.documentElement).toHaveClass("light"); // followed the OS change
  });
});
