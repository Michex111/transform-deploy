import "@testing-library/jest-dom/vitest";
import { configure } from "@testing-library/react";

// Pages are loaded on demand, and under a full run the first load of one can take longer than the default second.
configure({ asyncUtilTimeout: 4000 });

// The dashboard tests run against the in-browser mock control plane (src/api/mock.ts).
localStorage.setItem("mock", "1");

// jsdom has no layout engine: give charts and menus the few browser APIs they probe for.
class RO {
  observe() {}
  unobserve() {}
  disconnect() {}
}
globalThis.ResizeObserver ??= RO as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.releasePointerCapture ??= () => {};
window.scrollTo = () => {};

// jsdom has no matchMedia: a stub whose `matches` tests can flip (`setOsDark(true)`).
let osDark = false;
const listeners = new Set<() => void>();
window.matchMedia = ((query: string) => ({
  get matches() {
    return query.includes("dark") ? osDark : false;
  },
  media: query,
  addEventListener: (_: string, f: () => void) => listeners.add(f),
  removeEventListener: (_: string, f: () => void) => listeners.delete(f),
  addListener: () => {},
  removeListener: () => {},
  dispatchEvent: () => false,
  onchange: null,
})) as unknown as typeof window.matchMedia;
export function setOsDark(v: boolean) {
  osDark = v;
  listeners.forEach((f) => f());
}
