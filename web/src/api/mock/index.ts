/*
 * A tiny in-browser control plane for developing the dashboard without a backend.
 * Turn it on with `npm run dev:mock` (VITE_MOCK=1) or `localStorage.mock = "1"`.
 * It serves the shapes in control-plane/api/openapi.yaml for one org ("acme"); state lives in ./data.ts and mutations
 * change it until the page reloads. Register more endpoints with `route()` (see ./org.ts for the pattern).
 * `localStorage.mock_role = "viewer"` (or developer, admin) makes the mock user that role, to try permission gating.
 * `localStorage.mock_no_usage = "1"` makes the usage endpoint answer 404, like a control plane that doesn't serve it yet.
 */
import "./org";
import "./edge";
import "./platform";
import "./observability";
import "./traces";
import "./firewall";
import "./cdn";
import "./web-stats";
import "./blob";
import "./sandbox";
import "./drives";
import "./account";
import "./billing";
import "./security";
import "./auth";
export { MOCK, MOCK_SESSION_KEY, mockFetch, mockFollowLogs, mockLiveBuild, route } from "./router";
export { resetMock, mockBuildLines, setMockRole, getMockRole } from "./data";
export { mockFollowEvents } from "./org";
export { mockShell } from "./shell";
