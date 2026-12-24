// Whether the dashboard runs against the in-browser mock. Kept apart from the mock itself, which is large and loaded
// only when this is on.
export const MOCK = import.meta.env.VITE_MOCK === "1" || (typeof localStorage !== "undefined" && localStorage.getItem("mock") === "1");
export const MOCK_SESSION_KEY = "mock_session";
