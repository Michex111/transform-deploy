import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { resetMock } from "@/api/mock";
import { CHANGELOG, DOCS, GROUPS, docBySlug, parseFrontMatter, renderMarkdown } from "@/features/docs/content";
import { makeRouter } from "@/router";

function open(path: string, signedIn: boolean) {
  if (signedIn) localStorage.setItem("mock_session", "1");
  else localStorage.removeItem("mock_session");
  localStorage.removeItem("mock_role");
  resetMock();
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, refetchInterval: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(<QueryClientProvider client={qc}><RouterProvider router={router} /></QueryClientProvider>);
  return router;
}

const realMatchMedia = window.matchMedia;
afterEach(() => {
  window.matchMedia = realMatchMedia;
  cleanup();
});

describe("the public site", () => {
  it("shows the home page to a signed-out visitor at /", async () => {
    const router = open("/", false);
    expect(await screen.findByRole("heading", { level: 1, name: /Ship it free/ })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/");
    for (const l of screen.getAllByRole("link", { name: "Deploy now" })) expect(l).toHaveAttribute("href", "/signup");
    expect(screen.getByRole("link", { name: "Log in" })).toHaveAttribute("href", "/login");
    expect(screen.getByText("No credit card. Custom domain included.")).toBeInTheDocument();
  });

  it("sends a signed-in visitor at / to their dashboard", async () => {
    const router = open("/", true);
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme"));
  });

  it("/home shows the page even when signed in, with a Dashboard button", async () => {
    const router = open("/home", true);
    expect(await screen.findByRole("heading", { level: 1, name: /Ship it free/ })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/home");
    expect(await screen.findByRole("link", { name: "Dashboard" })).toHaveAttribute("href", "/");
    expect(screen.getAllByRole("link", { name: "Go to dashboard" }).length).toBeGreaterThan(0);
  });

  it("shows the newest changelog entries as Recently shipped, each linking to its entry", async () => {
    open("/home", false);
    const h = await screen.findByRole("heading", { level: 2, name: "Recently shipped" });
    const section = h.closest("section")!;
    const newest = CHANGELOG.slice(0, 5);
    for (const e of newest) {
      const card = within(section).getByRole("link", { name: new RegExp(e.title.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")) });
      expect(card).toHaveAttribute("href", `/changelog#${e.id}`);
    }
    expect(within(section).getByRole("link", { name: /Read the changelog/ })).toHaveAttribute("href", "/changelog");
  });

  it("has every section of the pitch, each linking into the docs", async () => {
    open("/home", false);
    await screen.findByRole("heading", { level: 1 });
    for (const h of ["Sleeps for free. Wakes in milliseconds.", "Push a monorepo. Only what changed deploys.", "Pro features on the free plan.", "Everything you need to run it.", "Start free. Upgrade when you need to.", "Deploy your next idea for free."]) {
      expect(screen.getByRole("heading", { level: 2, name: h })).toBeInTheDocument();
    }
    expect(screen.getByRole("link", { name: /How sleep and wake works/ })).toHaveAttribute("href", "/docs/sleep-and-wake");
    expect(screen.getAllByRole("img", { name: /wakes it in 38 milliseconds/ })).toHaveLength(2);
    expect(screen.getByRole("table", { name: /typical free tier/i })).toBeInTheDocument();
    expect(screen.getByRole("contentinfo")).toBeInTheDocument();
  });

  it("shows the terminal fully typed when there is no IntersectionObserver", async () => {
    open("/home", false);
    expect(await screen.findByText("✓ api ready in 41s")).toBeInTheDocument();
    expect(screen.getByText("git push origin main")).toBeInTheDocument();
  });

  it("under reduced motion nothing waits for a scroll and the lines stop rotating", async () => {
    window.matchMedia = ((q: string) => ({ matches: q.includes("reduce"), media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false, onchange: null })) as unknown as typeof window.matchMedia;
    open("/home", false);
    await screen.findByRole("heading", { level: 1 });
    const hidden = [...document.querySelectorAll("[data-reveal]")].filter((e) => e.getAttribute("data-in") !== "true");
    expect(hidden).toHaveLength(0);
    for (const l of ["For portfolio projects", "For side-project APIs", "For small teams"]) expect(screen.getByText(l).className).toContain("opacity-100");
  });

  it("the pricing toggle changes the prices", async () => {
    const user = userEvent.setup();
    open("/pricing", false);
    expect(await screen.findByLabelText("$12 per month")).toBeInTheDocument();
    expect(screen.getByLabelText("Free")).toBeInTheDocument();
    expect(screen.getByLabelText("$49 per month")).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: /Yearly/ }));
    expect(await screen.findByLabelText("$10 per month")).toBeInTheDocument();
    expect(screen.getByLabelText("$40.83 per month")).toBeInTheDocument();
    expect(screen.getByText("Most popular")).toBeInTheDocument();
  });

  it("the pricing page compares every plan and answers questions", async () => {
    const user = userEvent.setup();
    open("/pricing", false);
    const table = await screen.findByRole("table", { name: /every plan limit/i });
    expect(within(table).getByRole("row", { name: /Custom domains 3 25 200/ })).toBeInTheDocument();
    expect(within(table).getByRole("row", { name: /Service shell Not included Included Included/ })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Why is Pro priced per team/ }));
    expect(await screen.findByText(/One price covers the whole team/)).toBeInTheDocument();
  });

  it("the header menus open to the products and resources", async () => {
    const user = userEvent.setup();
    open("/home", false);
    const trigger = await screen.findByRole("button", { name: "Products" });
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("menuitem", { name: /Sleep and wake/ })).toBeInTheDocument();
  });

  it("changelog lists entries newest first", async () => {
    open("/changelog", false);
    const heads = await screen.findAllByRole("heading", { level: 2 });
    expect(heads.map((h) => h.textContent)).toEqual(CHANGELOG.map((e) => e.title));
    expect(CHANGELOG.map((e) => e.date)).toEqual([...CHANGELOG.map((e) => e.date)].sort().reverse());
  });

  it("help searches the docs", async () => {
    const user = userEvent.setup();
    open("/help", false);
    await user.type(await screen.findByRole("textbox", { name: "Search the docs" }), "firewall");
    expect(await within(screen.getByRole("main")).findByRole("link", { name: /Firewall/ })).toHaveAttribute("href", "/docs/firewall");
    await user.clear(screen.getByRole("textbox", { name: "Search the docs" }));
    await user.type(screen.getByRole("textbox", { name: "Search the docs" }), "zzzz");
    expect(await screen.findByText(/Nothing matches/)).toBeInTheDocument();
  });
});

describe("the docs", () => {
  it("/docs lists every group with its pages", async () => {
    open("/docs", false);
    await screen.findByRole("heading", { level: 1, name: "Documentation" });
    for (const g of GROUPS) if (DOCS.some((d) => d.group === g.id)) expect(screen.getByRole("heading", { level: 2, name: g.title })).toBeInTheDocument();
    expect(DOCS.length).toBeGreaterThanOrEqual(20);
  });

  it("renders a page with its outline, and the nav goes to another page", async () => {
    const user = userEvent.setup();
    const router = open("/docs/sleep-and-wake", false);
    expect(await screen.findByRole("heading", { level: 1, name: "Sleep and wake" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "How a wake works" })).toHaveAttribute("id", "how-a-wake-works");
    expect(within(screen.getByRole("complementary", { name: "On this page" })).getByRole("link", { name: "Settings" })).toBeInTheDocument();
    await user.click(within(screen.getAllByRole("navigation", { name: "Docs" })[0]!).getByRole("link", { name: "Domains" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/docs/domains"));
    expect(await screen.findByRole("heading", { level: 1, name: "Domains" })).toBeInTheDocument();
    expect(document.title).toBe("Domains · Transform");
  });

  it("links inside a page go through the router", async () => {
    const user = userEvent.setup();
    const router = open("/docs/getting-started", false);
    await user.click(within(await screen.findByRole("article")).getByRole("link", { name: "transform.yaml" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/docs/transform-yaml"));
  });

  it("an unknown docs page says Page not found", async () => {
    open("/docs/no-such-page", false);
    expect(await screen.findByText("Page not found")).toBeInTheDocument();
  });

  it("every in-site link in the docs and changelog points at a page that exists", () => {
    const slugs = new Set(DOCS.map((d) => d.slug));
    const bodies = [...DOCS.map((d) => ({ at: d.slug, body: d.body })), ...CHANGELOG.map((c) => ({ at: c.id, body: c.body }))];
    const bad: string[] = [];
    for (const { at, body } of bodies) {
      for (const m of body.matchAll(/\]\((\/[^)\s]*)\)/g)) {
        const [path] = m[1]!.split("#");
        if (path === "/pricing" || path === "/docs") continue;
        const slug = /^\/docs\/([^/]+)$/.exec(path!)?.[1];
        if (!slug || !slugs.has(slug)) bad.push(`${at}: ${m[1]}`);
      }
    }
    expect(bad).toEqual([]);
  });

  it("every page has a title, a description, a known group and no h1 of its own", () => {
    for (const d of DOCS) {
      expect(d.title, d.slug).not.toBe(d.slug);
      expect(d.description.length, d.slug).toBeGreaterThan(10);
      expect(GROUPS.some((g) => g.id === d.group), d.slug).toBe(true);
      expect(/^# /m.test(d.body), d.slug).toBe(false);
    }
    expect(new Set(DOCS.map((d) => d.slug)).size).toBe(DOCS.length);
  });

  it("parses front matter and builds an outline", () => {
    expect(parseFrontMatter("---\ntitle: A\norder: 2\n---\nbody")).toEqual({ meta: { title: "A", order: "2" }, body: "body" });
    expect(parseFrontMatter("no front matter").body).toBe("no front matter");
    const r = renderMarkdown("## One\n\ntext\n\n### Two `x`\n\n```sh\nls\n```");
    expect(r.toc).toEqual([{ id: "one", text: "One", depth: 2 }, { id: "two-x", text: "Two x", depth: 3 }]);
    expect(r.html).toContain('<h2 id="one">One</h2>');
    expect(docBySlug("storage")?.title).toBe("Storage");
  });

  it("the Storage page has the #sdk anchor the sidebar links to", () => {
    expect(renderMarkdown(docBySlug("storage")!.body).toc.map((t) => t.id)).toContain("sdk");
  });
});
