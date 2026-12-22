import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render } from "@testing-library/react";
import { resetMock } from "@/api/mock";
import { db, type Db } from "@/api/mock/data";
import { mockFailures } from "@/api/mock/router";
import { makeRouter } from "@/router";

/** Render the whole app at `path`, signed in to a fresh mock backend (as `role`, default owner); `setup` can adjust its data first. */
export function openApp(path: string, role?: "viewer" | "developer" | "admin" | "owner", setup?: (d: Db) => void) {
  localStorage.setItem("mock_session", "1");
  if (role) localStorage.setItem("mock_role", role);
  else localStorage.removeItem("mock_role");
  localStorage.removeItem("projects-view");
  localStorage.removeItem("projects-sort");
  localStorage.removeItem("favorites:acme");
  localStorage.removeItem("mock_no_usage");
  resetMock();
  mockFailures.length = 0;
  setup?.(db);
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, refetchInterval: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}
