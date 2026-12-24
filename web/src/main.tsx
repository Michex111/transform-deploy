import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { ApiError } from "./api/client";
import { toast, Toaster } from "./components/ui/toaster";
import { watchSystemTheme } from "./lib/theme";
import { makeRouter } from "./router";
import "./styles/globals.css";

// A refresh that fails keeps what is on screen (a first load that fails is shown by the page itself), so say it is stale.
const onStale = (hasData: boolean) => hasData && toast.error("Couldn't refresh. Showing what was loaded before.", { id: "stale" });
// An expired session (401 from any call after the first load) sends the user to sign in and back.
const onError = (e: unknown) => {
  if (e instanceof ApiError && e.status === 401 && !location.pathname.startsWith("/login")) {
    void router.navigate({ to: "/login", search: { return_to: location.pathname + location.search } });
  }
};
const qc = new QueryClient({
  // The sign-in check itself is not an expired session: the public pages use it to tell signed-out visitors apart.
  queryCache: new QueryCache({ onError: (e, q) => { if (q.queryKey[0] === "me") return; onError(e); if (!(e instanceof ApiError && e.status === 401)) onStale(q.state.data !== undefined); } }),
  mutationCache: new MutationCache({ onError }),
  defaultOptions: { queries: { staleTime: 5_000, refetchOnWindowFocus: false, retry: (n, e) => !(e instanceof ApiError && (e.status < 500 || e.status === 501)) && n < 2 } },
});
const router = makeRouter(qc);
watchSystemTheme(); // in "system" theme mode, follow the OS light/dark setting

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
      <Toaster />
    </QueryClientProvider>
  </StrictMode>,
);
