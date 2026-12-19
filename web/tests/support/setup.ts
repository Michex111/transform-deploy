import "@testing-library/jest-dom/vitest";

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
