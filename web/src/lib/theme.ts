export type ThemeMode = "system" | "light" | "dark";

const KEY = "theme";
const mq = () => matchMedia("(prefers-color-scheme: dark)");

export function getThemeMode(): ThemeMode {
  const t = localStorage.getItem(KEY);
  return t === "light" || t === "dark" ? t : "system";
}

/** Put the `dark` / `light` class on <html> for a mode ("system" follows the OS setting). */
export function applyTheme(mode: ThemeMode) {
  const dark = mode === "system" ? mq().matches : mode === "dark";
  document.documentElement.classList.toggle("dark", dark);
  document.documentElement.classList.toggle("light", !dark);
}

export function setThemeMode(mode: ThemeMode) {
  if (mode === "system") localStorage.removeItem(KEY);
  else localStorage.setItem(KEY, mode);
  applyTheme(mode);
}

/** While in system mode, follow OS changes. Returns an unsubscribe function. */
export function watchSystemTheme(): () => void {
  const m = mq();
  const on = () => getThemeMode() === "system" && applyTheme("system");
  m.addEventListener("change", on);
  return () => m.removeEventListener("change", on);
}
