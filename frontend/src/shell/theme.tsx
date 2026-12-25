import { Moon, Sun } from "lucide-react";
import { useCallback, useSyncExternalStore } from "react";

export type PortalTheme = "hallway" | "midnight";

const STORAGE_KEY = "sf_portal_theme";
const listeners = new Set<() => void>();

function readStoredTheme(): PortalTheme {
  if (typeof window === "undefined") return "hallway";
  try {
    return window.localStorage.getItem(STORAGE_KEY) === "midnight" ? "midnight" : "hallway";
  } catch {
    return "hallway";
  }
}

function applyTheme(theme: PortalTheme): void {
  if (typeof document === "undefined") return;
  document.documentElement.dataset.theme = theme;
  document.documentElement.style.colorScheme = theme === "midnight" ? "dark" : "light";
}

function persistTheme(theme: PortalTheme): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(STORAGE_KEY, theme);
  } catch {
    // Ignore storage failures (private browsing / restricted environments).
  }
}

let currentTheme: PortalTheme = "hallway";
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
  return "hallway";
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
    commitTheme(currentTheme === "midnight" ? "hallway" : "midnight", true);
  }, []);

  return { theme, setTheme, toggle };
}

export function PortalThemeToggle() {
  const { theme, toggle } = usePortalTheme();
  const isMidnight = theme === "midnight";
  const label = isMidnight ? "Switch to Hallway mode" : "Switch to Midnight mode";

  return (
    <button
      type="button"
      className="tb-theme-btn"
      onClick={toggle}
      aria-label={label}
      title={label}
    >
      {isMidnight ? <Sun size={15} aria-hidden="true" /> : <Moon size={15} aria-hidden="true" />}
      <span>{isMidnight ? "Hallway" : "Midnight"}</span>
    </button>
  );
}
