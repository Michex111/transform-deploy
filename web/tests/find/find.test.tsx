import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { LogViewer, type LogLine } from "@/components/app/log-viewer";
import { score } from "@/components/ui/command";
import { crumbHrefs } from "@/lib/crumbs";
import { openApp } from "../support/app";

const S = "/acme/p/p-1/s/se-1";
const find = async () => {
  await userEvent.keyboard("{Control>}k{/Control}");
  return within(await screen.findByRole("dialog", { name: "Find" }));
};

describe("Find", () => {
  it("answers a setting by what it does, with the page that has it", async () => {
    const router = openApp(S);
    await screen.findByRole("heading", { level: 1, name: "api" });
    const d = await find();
    await userEvent.type(d.getByRole("combobox"), "sleep idle");
    await userEvent.click(await d.findByRole("option", { name: /Sleep when idle/ }));
    expect(router.state.location.pathname).toBe(`${S}/settings/runtime`);
  });

  it("lists pages lately visited under Recent", async () => {
    openApp("/acme/members");
    await screen.findByRole("heading", { level: 1, name: "Members" });
    let d = await find();
    await userEvent.type(d.getByRole("combobox"), "usage");
    await userEvent.click(d.getByRole("option", { name: /^Usage/ }));
    await screen.findByRole("heading", { level: 1, name: "Usage" });
    d = await find();
    const recent = within(d.getByRole("group", { name: "Recent" }));
    expect(recent.getByRole("option", { name: /Members/ })).toBeInTheDocument();
  });

  it("works on the account pages", async () => {
    openApp("/account");
    await screen.findByRole("heading", { level: 1 });
    const d = await find();
    expect(d.getByRole("option", { name: /^Tokens/ })).toBeInTheDocument();
    expect(d.getByRole("option", { name: /^Projects/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Switch organization", hidden: true })).toHaveTextContent("Acme");
  });

  it("finds docs", async () => {
    openApp("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    const d = await find();
    await userEvent.type(d.getByRole("combobox"), "transform.yaml");
    expect((await d.findAllByRole("option", { name: /Docs \// })).length).toBeGreaterThan(0);
  });

  it("needs every word, and ranks a title that starts with the text first", () => {
    const e = (title: string, subtitle = "") => ({ id: title, title, subtitle, icon: null, run: () => {} });
    expect(score(e("Domains"), "dom")).toBeGreaterThan(score(e("Custom domains"), "dom"));
    expect(score(e("Domains", "storefront"), "domains store")).toBeGreaterThan(0);
    expect(score(e("Domains"), "domains zzz")).toBe(0);
    expect(score({ ...e("Domains"), searchOnly: true }, "")).toBe(0);
  });
});

describe("breadcrumbs", () => {
  const at = { org: "acme", projectId: "p-1", se: "se-1" };
  it("link each word that names a page", () => {
    expect(crumbHrefs(["CDN", "Routing Rules", "History"], at)).toEqual([`${S}/cdn`, `${S}/cdn/routing`, undefined]);
    expect(crumbHrefs(["Storage", "Blob"], at)).toEqual(["/acme/stores", undefined]);
    expect(crumbHrefs(["Observability", "Instances"], { org: "acme" })).toEqual(["/acme/observability", "/acme/observability/instances"]);
  });

  it("are links in the top bar", async () => {
    const router = openApp(`${S}/firewall/rules`);
    const bar = await screen.findByRole("navigation", { name: "Breadcrumb" });
    await userEvent.click(within(bar).getByRole("link", { name: "Firewall" }));
    expect(router.state.location.pathname).toBe(`${S}/firewall`);
  });
});

describe("build log", () => {
  const lines: LogLine[] = ["Cloning", "Installing left-pad", "Building", "Installing done"].map((text) => ({ time: "10:00:00.000", text }));
  beforeEach(() => history.replaceState(null, "", "/"));

  it("steps through matches and shows them among the other lines", async () => {
    render(<LogViewer lines={lines} />);
    await userEvent.type(screen.getByLabelText("Find in logs"), "installing");
    expect(screen.queryByText("Cloning")).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("1 of 2");
    await userEvent.click(screen.getByRole("button", { name: "Next match" }));
    expect(screen.getByRole("status")).toHaveTextContent("2 of 2");
    await userEvent.click(screen.getByRole("checkbox", { name: "Matches only" }));
    expect(screen.getByText("Cloning")).toBeInTheDocument();
  });

  it("links a line by its number", async () => {
    render(<LogViewer lines={lines} />);
    await userEvent.click(screen.getByRole("link", { name: "Link to line 3" }));
    expect(location.hash).toBe("#L3");
  });

  it("keeps only the lines on screen for a long log", () => {
    render(<LogViewer lines={Array.from({ length: 5000 }, (_, i) => ({ time: "10:00:00.000", text: `line ${i}` }))} />);
    expect(screen.getByText("5000 lines")).toBeInTheDocument();
    expect(screen.queryAllByRole("link").length).toBeLessThan(200);
  });
});
