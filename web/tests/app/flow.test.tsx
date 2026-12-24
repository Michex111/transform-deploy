import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { makeRouter } from "@/router";

export function open(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, refetchInterval: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

beforeEach(() => {
  localStorage.removeItem("mock_session");
  document.documentElement.className = "dark";
});

describe("signed out", () => {
  it("sends a protected page to /login and offers both ways in", async () => {
    const router = open("/acme");
    expect(await screen.findByRole("heading", { name: "Log in to Transform" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/login");
    expect(router.state.location.search).toMatchObject({ return_to: "/acme" });
    expect(screen.getByRole("button", { name: /Continue with GitHub/ })).toBeInTheDocument();
    expect(screen.getByLabelText("Email or username")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Log In" })).toBeInTheDocument();
  });

  it("shows why a GitHub sign-in failed when the control plane sends the browser back to /", async () => {
    const router = open("/?github_error=github_taken");
    expect(await screen.findByRole("heading", { name: "Log in to Transform" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/login");
    expect(screen.getByRole("alert")).toHaveTextContent("already linked to another Transform user");
  });

  it("falls back to a generic message for an unknown GitHub error code", async () => {
    open("/login?github_error=whatever");
    expect(await screen.findByRole("alert")).toHaveTextContent("GitHub sign-in didn't complete");
  });

  it("links sign in and sign up to each other", async () => {
    open("/login");
    await userEvent.click(await screen.findByRole("link", { name: "Sign up" }));
    expect(await screen.findByRole("heading", { name: "Create your Transform account" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("link", { name: "Log in" }));
    expect(await screen.findByRole("heading", { name: "Log in to Transform" })).toBeInTheDocument();
  });
});

describe("signed in", () => {
  it("goes from sign-in through projects, a deployment's build log, runtime logs and observability", async () => {
    const user = userEvent.setup();
    const router = open("/login?return_to=%2Facme");
    await user.type(await screen.findByLabelText("Email or username"), "ada");
    await user.type(screen.getByLabelText("Password"), "correct-horse");
    await user.click(screen.getByRole("button", { name: "Log In" }));

    // Projects, back at the page we came from.
    const card = await screen.findByRole("link", { name: /storefront/ });
    expect(router.state.location.pathname).toBe("/acme");
    await user.click(card);
    expect(await screen.findByRole("heading", { name: "storefront" })).toBeInTheDocument();

    // Deployments: commit messages come from pushes; the filter narrows the list.
    const nav = () => within(screen.getByRole("navigation", { name: "Main" }));
    await user.click(await screen.findByRole("link", { name: "Open api in production" }));
    expect(await screen.findByRole("region", { name: "Current deployment" })).toBeInTheDocument(); // the service overview
    await user.click(nav().getByRole("link", { name: "Deployments" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Deployments" })).toBeInTheDocument();
    expect(await screen.findByText("fix: round cart totals to cents")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Add Filter/ }));
    await user.click(await screen.findByRole("checkbox", { name: /Error/ }));
    await user.keyboard("{Escape}"); // close the filter popover
    expect(await screen.findByText("refactor: split orders service")).toBeInTheDocument();
    expect(screen.queryByText("fix: round cart totals to cents")).not.toBeInTheDocument();

    // The failed deployment's detail shows its error and the build log with a tinted error row.
    expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/deployments");
    await user.click(screen.getByRole("link", { name: /Open deployment d-2/ }));
    expect(await screen.findByRole("heading", { name: "Deployment Details" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("build failed");
    const log = await screen.findByRole("log");
    const failing = await within(log).findByText(/did not complete successfully/);
    expect(failing.parentElement?.className).toContain("bg-red");

    // Runtime logs.
    await user.click(nav().getByRole("link", { name: "Logs" }));
    expect(await screen.findByRole("table", { name: "Runtime logs" })).toBeInTheDocument();
    expect(await screen.findAllByRole("row")).not.toHaveLength(0);

    // Observability: the sidebar is showing the Logs panel, so go Back to the root list first.
    await user.click(screen.getByRole("button", { name: "Back" }));
    await user.click(nav().getByRole("link", { name: "Observability" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Observability" })).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Edge Requests" })).toBeInTheDocument();
  });
});
