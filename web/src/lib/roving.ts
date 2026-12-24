import type { KeyboardEvent } from "react";

/** Arrow keys for a tab list or radio group: moves to the neighbour and selects it. Put on the container. */
export function onArrowKeys(e: KeyboardEvent<HTMLElement>) {
  const step = e.key === "ArrowRight" || e.key === "ArrowDown" ? 1 : e.key === "ArrowLeft" || e.key === "ArrowUp" ? -1 : 0;
  if (!step && e.key !== "Home" && e.key !== "End") return;
  const items = [...e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"],[role="radio"]')].filter((x) => !x.hasAttribute("disabled"));
  const at = items.indexOf(document.activeElement as HTMLElement);
  if (at < 0) return;
  e.preventDefault();
  const next = items[e.key === "Home" ? 0 : e.key === "End" ? items.length - 1 : (at + step + items.length) % items.length]!;
  next.focus();
  next.click();
}
