import { Monitor, Moon, Sun } from "lucide-react";
import { useEffect, useState } from "react";
import { Segmented } from "@/components/ui/segmented";
import { Button } from "@/components/ui/button";
import { getThemeMode, setThemeMode, watchSystemTheme, type ThemeMode } from "@/lib/theme";

/** Kept for existing imports: the dark/light flip used by the sign-in pages. */
export function applyTheme(dark: boolean) {
  setThemeMode(dark ? "dark" : "light");
}

/** A single icon button that flips between light and dark (sign-in pages). */
export function ThemeToggle() {
  const [dark, setDark] = useState(() => document.documentElement.classList.contains("dark"));
  useEffect(() => watchSystemTheme(), []);
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={dark ? "Switch to light theme" : "Switch to dark theme"}
      onClick={() => {
        applyTheme(!dark);
        setDark(!dark);
      }}
    >
      {dark ? <Sun strokeWidth={1.5} /> : <Moon strokeWidth={1.5} />}
    </Button>
  );
}

/** The account-menu control: system, light or dark, as three icons. */
export function ThemeSegmented() {
  const [mode, setMode] = useState<ThemeMode>(getThemeMode);
  useEffect(() => watchSystemTheme(), []);
  return (
    <Segmented
      label="Theme"
      iconOnly
      value={mode}
      onChange={(m) => {
        setThemeMode(m);
        setMode(m);
      }}
      options={[
        { value: "system", label: "System", icon: <Monitor strokeWidth={1.5} /> },
        { value: "light", label: "Light", icon: <Sun strokeWidth={1.5} /> },
        { value: "dark", label: "Dark", icon: <Moon strokeWidth={1.5} /> },
      ]}
    />
  );
}
