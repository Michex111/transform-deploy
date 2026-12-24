import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, vi } from "vitest";
import { openApp } from "../support/app";

afterEach(() => vi.useRealTimers());

describe("activity", () => {
  it("lists events with readable text and links deploy events to their deployment", async () => {
    openApp("/acme/activity");
    const list = await screen.findByRole("list", { name: "Events" });
    expect(await within(list).findByText(/Deployment failed: build failed: exit status 1/)).toBeInTheDocument();
    expect(within(list).getByText(/Instance 0 exited on its own \(exit code 137\)/)).toBeInTheDocument();
    expect(within(list).getByText("Plan changed from hobby to team")).toBeInTheDocument();
    const link = (await within(list).findAllByRole("link", { name: /storefront · api · production/ }))[0]!;
    expect(link.getAttribute("href")).toMatch(/^\/acme\/p\/p-1\/s\/se-1\/deployments\//);
  });

  it("filters by type, and the filter is in the URL", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/activity");
    const list = await screen.findByRole("list", { name: "Events" });
    await within(list).findByText(/Instance 0 exited/);
    await user.click(screen.getByRole("button", { name: "Deployments" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ group: "deploys" }));
    await waitFor(() => expect(screen.queryByText(/Instance 0 exited/)).not.toBeInTheDocument());
    expect((await within(await screen.findByRole("list", { name: "Events" })).findAllByRole("listitem")).length).toBeGreaterThan(3);
    await user.click(screen.getByRole("button", { name: "All" }));
    expect(await screen.findByText(/Instance 0 exited/)).toBeInTheDocument();
  });

  it("adds events that arrive over the live stream", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    openApp("/acme/activity");
    const list = await screen.findByRole("list", { name: "Events" });
    await within(list).findByText(/Instance 0 exited/);
    const before = within(list).getAllByRole("listitem").length;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(6100); // the mock stream emits one event every 6s
    });
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Events" })).getAllByRole("listitem").length).toBe(before + 1));
  });
});
