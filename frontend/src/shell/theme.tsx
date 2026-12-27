import { Moon, Sun } from "lucide-react";
import { useCallback, useSyncExternalStore } from "react";

export type PortalTheme = "light" | "dark";

const STORAGE_KEY = "sf_portal_theme";
const listeners = new Set<() => void>();

function readStoredTheme(): PortalTheme {
  if (typeof window === "undefined") return "light";
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw === "dark" || raw === "midnight") return "dark";
    return "light";
  } catch {
    return "light";
  }
}

function applyTheme(theme: PortalTheme): void {
  if (typeof document === "undefined") return;
  document.documentElement.dataset.theme = theme;
  // Both Light (#20309A Royal Blue base) and Dark (#0D1447 Midnight Royal base) use Pure White (#FFFFFF) text.
  document.documentElement.style.colorScheme = "dark";
}

function persistTheme(theme: PortalTheme): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(STORAGE_KEY, theme);
  } catch {
    // Ignore storage failures (private browsing / restricted environments).
  }
}

let currentTheme: PortalTheme = "light";
let initialized = false;

function notify(): void {
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function getSnapshot(): PortalTheme {
  return currentTheme;
}

function getServerSnapshot(): PortalTheme {
  return "light";
}

function commitTheme(theme: PortalTheme, persist = true): void {
  currentTheme = theme;
  applyTheme(theme);
  if (persist) persistTheme(theme);
  notify();
}

export function initPortalTheme(): PortalTheme {
  const theme = readStoredTheme();
  initialized = true;
  currentTheme = theme;
  applyTheme(theme);
  notify();
  return theme;
}

export function usePortalTheme() {
  if (!initialized && typeof document !== "undefined") {
    initialized = true;
    currentTheme = readStoredTheme();
    applyTheme(currentTheme);
  }
  const theme = useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);

  const setTheme = useCallback((next: PortalTheme) => {
    commitTheme(next, true);
  }, []);

  const toggle = useCallback(() => {
    commitTheme(currentTheme === "dark" ? "light" : "dark", true);
  }, []);

  return { theme, setTheme, toggle };
}

export function PortalThemeToggle() {
  const { theme, toggle } = usePortalTheme();
  const isDark = theme === "dark";
  const label = isDark ? "Switch to Light mode" : "Switch to Dark mode";

  return (
    <button
      type="button"
      className="tb-theme-btn"
      onClick={toggle}
      aria-label={label}
      title={label}
    >
      {isDark ? <Sun size={15} aria-hidden="true" /> : <Moon size={15} aria-hidden="true" />}
      <span>{isDark ? "Light" : "Dark"}</span>
    </button>
  );
}
