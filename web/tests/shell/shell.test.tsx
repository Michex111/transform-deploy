import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { openApp } from "../support/app";

const bell = () => screen.findByRole("button", { name: /^Notifications/ });
const popover = () => screen.findByRole("dialog", { name: "Notifications" });

beforeEach(() => localStorage.removeItem("notifications:acme"));

describe("notifications bell", () => {
  it("shows what went wrong, with an unread count, and says so when read", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    const b = await screen.findByRole("button", { name: /Notifications, \d+ unread/ });
    await user.click(b);
    const pop = within(await popover());
    const inbox = await pop.findByRole("list", { name: "Inbox" });
    expect(within(inbox).getAllByRole("listitem").length).toBeGreaterThan(0);
    expect(within(inbox).getAllByText(/Deployment failed/).length).toBeGreaterThan(0);
    await user.click(pop.getByRole("button", { name: "Mark all as read" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Notifications" })).toBeInTheDocument());
    expect(pop.queryByRole("button", { name: "Mark all as read" })).not.toBeInTheDocument();
  });

  it("archives one, finds it in the Archive tab, and moves it back", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await user.click(await bell());
    const pop = within(await popover());
    const inbox = await pop.findByRole("list", { name: "Inbox" });
    const before = (await within(inbox).findAllByRole("listitem")).length;
    await user.click(within(inbox).getAllByRole("button", { name: "Archive notification" })[0]!);
    await waitFor(() => expect(within(pop.getByRole("list", { name: "Inbox" })).queryAllByRole("listitem")).toHaveLength(before - 1));
    await user.click(pop.getByRole("tab", { name: "Archive" }));
    const archive = await pop.findByRole("list", { name: "Archive" });
    expect(within(archive).getAllByRole("listitem")).toHaveLength(1);
    await user.click(within(archive).getByRole("button", { name: "Move to inbox" }));
    expect(await pop.findByText("Nothing archived")).toBeInTheDocument();
  });

  it("keeps the marks in this browser", async () => {
    const user = userEvent.setup();
    openApp("/acme");
    await user.click(await bell());
    await user.click(await within(await popover()).findByRole("button", { name: "Mark all as read" }));
    await waitFor(() => expect(JSON.parse(localStorage.getItem("notifications:acme")!).read.length).toBeGreaterThan(0));
  });

  it("a notification links to the deployment and counts as read", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme");
    await user.click(await bell());
    const pop = within(await popover());
    const inbox = await pop.findByRole("list", { name: "Inbox" });
    const link = (await within(inbox).findAllByRole("link"))[0]!;
    await user.click(link);
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/s\/se-\d+/));
    expect(JSON.parse(localStorage.getItem("notifications:acme")!).read.length).toBeGreaterThan(0);
  });
});

describe("mobile navigation", () => {
  it("opens the sidebar as a drawer and closes it when a page is chosen", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1");
    await user.click(await screen.findByRole("button", { name: "Open navigation" }));
    const drawer = within(await screen.findByRole("dialog", { name: "Navigation" }));
    expect(drawer.getByRole("button", { name: /Find/ })).toBeInTheDocument();
    await user.click(drawer.getByRole("link", { name: "Activity" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/activity"));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Navigation" })).not.toBeInTheDocument());
  });
});

describe("keyboard and landmarks", () => {
  it("has a skip link to the main content", async () => {
    openApp("/acme");
    expect(await screen.findByRole("link", { name: "Skip to content" })).toHaveAttribute("href", "#main");
    expect(screen.getByRole("main")).toHaveAttribute("id", "main");
  });
});
