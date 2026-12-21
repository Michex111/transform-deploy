import { QueryClient } from "@tanstack/react-query";
import { createMemoryHistory } from "@tanstack/react-router";
import { cleanup, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { db } from "@/api/mock/data";
import { makeRouter } from "@/router";
import { openApp } from "../support/app";

/**
 * Route sweep (PLAN §4): open every page of the app as an owner and flag a page with no <h1>, text that betrays a bug
 * ("undefined", "NaN", "[object Object]") or an error screen. The route list comes from the router itself, so a new page is
 * covered the day it is added.
 */
const paramsOf = (): Record<string, string> => ({
  $org: "acme",
  $projectId: "p-1",
  $se: "se-1",
  $deploymentId: db.deployments["se-1"]![0]!.id,
  $id: db.notebooks[0]!.id,
  $sid: db.blob.stores[0]!.id,
  $sbid: "sb-1",
  $chart: "cpu",
});

function routePaths(): string[] {
  const r = makeRouter(new QueryClient(), createMemoryHistory({ initialEntries: ["/"] }));
  return Object.keys(r.routesByPath).filter((p) => p !== "/docs/$" && p !== "/$org/p/$projectId/s/$se/cdn/routing/$rid");
}

const JUNK = [/\bundefined\b/, /\bNaN\b/, /\[object Object\]/, /Something went wrong/, /Page not found/];

describe("route sweep", () => {
  it("every page has a title and no broken text", async () => {
    resetFirst();
    const problems: string[] = [];
    const paths = routePaths();
    expect(paths.length).toBeGreaterThan(90);
    for (const route of paths) {
      const url = route.replace(/\$\w+/g, (m) => paramsOf()[m] ?? m) || "/";
      if (url === "/") continue; // the home page redirects signed-in people; covered by tests/marketing
      cleanup();
      openApp(url);
      try {
        await screen.findAllByRole("heading", { level: 1, hidden: true }, { timeout: 6000 }); // hidden: a dialog route (import) hides the page behind it
        await new Promise((r) => setTimeout(r, 60));
      } catch {
        problems.push(`${url}: no <h1>`);
        continue;
      }
      await waitFor(() => expect(document.querySelectorAll('[aria-busy="true"]').length).toBe(0), { timeout: 1500 }).catch(() => {});
      const text = document.body.textContent ?? "";
      for (const j of JUNK) if (j.test(text)) problems.push(`${url}: ${j}`);
    }
    expect(problems).toEqual([]);
  }, 600_000);
});

function resetFirst() {
  openApp("/acme");
  cleanup();
}
