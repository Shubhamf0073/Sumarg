import * as SecureStore from "expo-secure-store";
import type { ComponentProps, ReactNode } from "react";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { Platform, useColorScheme } from "react-native";
import { bold } from "./font";

const THEME_KEY = "sumarg.themeMode";
const IS_TEST = typeof process !== "undefined" && Boolean(process.env?.JEST_WORKER_ID);

export type Theme = {
  bg: string;
  surface: string;
  surfaceSubtle: string;
  headerBg: string;
  headerInk: string;
  tabBg: string;
  border: string;
  cardTopEdge: string;
  ink: string;
  sub: string;
  muted: string;
  placeholder: string;
  primary: string;
  primaryOnFill: string;
  primarySoft: string;
  primaryInk: string;
  accent: string;
  accentSoft: string;
  signal: string;
  signalOnFill: string;
  lime: string;
  limeInk: string;
  green: string;
  greenSoft: string;
  amber: string;
  amberSoft: string;
  red: string;
  redSoft: string;
  dangerBg: string;
  dangerOnFill: string;
  blue: string;
  blueSoft: string;
  neutral: string;
  neutralSoft: string;
  overlay: string;
  dark: boolean;
};

export const LIGHT: Theme = {
  bg: "#F5F7FB",
  surface: "#FFFFFF",
  surfaceSubtle: "#EEF2F9",
  headerBg: "#19235B",
  headerInk: "#FFFFFF",
  tabBg: "#FFFFFF",
  border: "#E2E7F0",
  cardTopEdge: "#E2E7F0",
  ink: "#0F172A",
  sub: "#475569",
  muted: "#64748B",
  placeholder: "#94A3B8",
  primary: "#2446C8",
  primaryOnFill: "#FFFFFF",
  primarySoft: "#E8EEFC",
  primaryInk: "#1E3A8A",
  accent: "#2446C8",
  accentSoft: "#E8EEFC",
  signal: "#C62828",
  signalOnFill: "#FFFFFF",
  lime: "#15803D",
  limeInk: "#FFFFFF",
  green: "#15803D",
  greenSoft: "#DCFCE7",
  amber: "#B45309",
  amberSoft: "#FEF3C7",
  red: "#B91C1C",
  redSoft: "#FEF2F2",
  dangerBg: "#C62828",
  dangerOnFill: "#FFFFFF",
  blue: "#2446C8",
  blueSoft: "#E8EEFC",
  neutral: "#475569",
  neutralSoft: "#EEF2F9",
  overlay: "rgba(15, 23, 42, 0.56)",
  dark: false,
};

export const DARK: Theme = {
  bg: "#121726",
  surface: "#1A2033",
  surfaceSubtle: "#222A42",
  headerBg: "#0D111E",
  headerInk: "#F1F5FF",
  tabBg: "#0D111E",
  border: "#28324E",
  cardTopEdge: "rgba(255, 255, 255, 0.08)",
  ink: "#F1F5F9",
  sub: "#94A3B8",
  muted: "#6E7B96",
  placeholder: "#64748B",
  primary: "#3B63F6",
  primaryOnFill: "#FFFFFF",
  primarySoft: "#1E2E5C",
  primaryInk: "#93B4FF",
  accent: "#3B63F6",
  accentSoft: "#1E2E5C",
  signal: "#DC2626",
  signalOnFill: "#FFFFFF",
  lime: "#4ADE80",
  limeInk: "#052E16",
  green: "#4ADE80",
  greenSoft: "#143326",
  amber: "#F59E0B",
  amberSoft: "#382814",
  red: "#FCA5A5",
  redSoft: "#35171D",
  dangerBg: "#DC2626",
  dangerOnFill: "#FFFFFF",
  blue: "#93B4FF",
  blueSoft: "#1E2E5C",
  neutral: "#94A3B8",
  neutralSoft: "#222A42",
  overlay: "rgba(6, 10, 24, 0.76)",
  dark: true,
};

export type ThemeMode = "system" | "light" | "dark";
export type Tone = "primary" | "green" | "amber" | "red" | "blue" | "sub" | "neutral";

type ThemeContextValue = {
  mode: ThemeMode;
  setMode: (mode: ThemeMode) => void;
  theme: Theme;
};

const ThemeContext = createContext<ThemeContextValue | null>(null);

const noopSetMode = (_mode: ThemeMode) => {};

function resolveTheme(mode: ThemeMode, systemScheme: ReturnType<typeof useColorScheme>): Theme {
  if (mode === "dark") return DARK;
  if (mode === "light") return LIGHT;
  return systemScheme === "dark" ? DARK : LIGHT;
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [mode, setModeState] = useState<ThemeMode>("system");
  const systemScheme = useColorScheme();
  const changedRef = useRef(false);

  useEffect(() => {
    if (IS_TEST) return;
    let alive = true;
    SecureStore.getItemAsync(THEME_KEY)
      .then((saved) => {
        if (!alive || changedRef.current) return;
        if (saved === "light" || saved === "dark" || saved === "system") {
          setModeState(saved);
        }
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, []);

  const setMode = useCallback((next: ThemeMode) => {
    changedRef.current = true;
    setModeState(next);
    if (IS_TEST) return;
    void SecureStore.setItemAsync(THEME_KEY, next).catch(() => {});
  }, []);

  const theme = useMemo(() => resolveTheme(mode, systemScheme), [mode, systemScheme]);
  const value = useMemo(() => ({ mode, setMode, theme }), [mode, setMode, theme]);
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

/**
 * Active colour palette. Safe to call outside `ThemeProvider` (e.g. Jest unit tests that mount a screen directly),
 * where it follows the phone's `useColorScheme()`.
 */
export function useTheme(): Theme {
  const ctx = useContext(ThemeContext);
  const systemScheme = useColorScheme();
  if (ctx) return ctx.theme;
  return systemScheme === "dark" ? DARK : LIGHT;
}

export function useThemeMode(): { mode: ThemeMode; setMode: (mode: ThemeMode) => void } {
  const ctx = useContext(ThemeContext);
  if (ctx) return { mode: ctx.mode, setMode: ctx.setMode };
  return { mode: "system", setMode: noopSetMode };
}

export function toneColors(theme: Theme, tone: Tone): { fg: string; bg: string } {
  switch (tone) {
    case "primary":
      return { fg: theme.primaryInk, bg: theme.primarySoft };
    case "green":
      return { fg: theme.green, bg: theme.greenSoft };
    case "amber":
      return { fg: theme.amber, bg: theme.amberSoft };
    case "red":
      return { fg: theme.red, bg: theme.redSoft };
    case "blue":
      return { fg: theme.blue, bg: theme.blueSoft };
    case "sub":
    case "neutral":
      return { fg: theme.neutral, bg: theme.neutralSoft };
  }
}

export function toneFg(theme: Theme, tone: Tone | keyof typeof LEGACY_TONES): string {
  switch (tone) {
    case "primary":
      return theme.primaryInk;
    case "green":
      return theme.green;
    case "amber":
      return theme.amber;
    case "red":
      return theme.red;
    case "blue":
      return theme.blue;
    case "sub":
    case "neutral":
      return theme.sub;
    case "ink":
      return theme.ink;
    case "bg":
    case "card":
    case "line":
      return theme.sub;
  }
}

const LEGACY_TONES = {
  bg: true,
  card: true,
  ink: true,
  sub: true,
  line: true,
  blue: true,
  green: true,
  amber: true,
  red: true,
};

/** Shared header and tab bar styling for Parent, Student, Driver, and Staff navigators. */
export function tabScreenOptions(theme: Theme) {
  return {
    headerShown: true,
    headerStyle: {
      backgroundColor: theme.headerBg,
      borderBottomColor: theme.dark ? theme.border : "#141C4A",
      borderBottomWidth: 1,
    },
    headerTintColor: theme.headerInk,
    headerTitleStyle: {
      color: theme.headerInk,
      fontSize: 18,
      ...bold("700"),
    },
    headerShadowVisible: false,
    tabBarStyle: {
      backgroundColor: theme.tabBg,
      borderTopColor: theme.border,
      borderTopWidth: 1,
      minHeight: Platform.OS === "ios" ? 84 : 62,
      paddingTop: 6,
      paddingBottom: Platform.OS === "ios" ? 24 : 8,
    },
    tabBarActiveTintColor: theme.primary,
    tabBarInactiveTintColor: theme.dark ? "#8B98BD" : theme.muted,
    tabBarLabelStyle: {
      fontSize: 11,
      ...bold("600"),
    },
  } as const;
}

export type ThemeProviderProps = ComponentProps<typeof ThemeProvider>;
