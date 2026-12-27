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
  bg: "#20309A",
  surface: "#2536A8",
  surfaceSubtle: "#1B2886",
  headerBg: "#1B2886",
  headerInk: "#FFFFFF",
  tabBg: "#1B2886",
  border: "rgba(255, 255, 255, 0.22)",
  cardTopEdge: "rgba(255, 255, 255, 0.30)",
  ink: "#FFFFFF",
  sub: "rgba(255, 255, 255, 0.90)",
  muted: "rgba(255, 255, 255, 0.72)",
  placeholder: "rgba(255, 255, 255, 0.56)",
  primary: "#BB232B",
  primaryOnFill: "#FFFFFF",
  primarySoft: "rgba(255, 255, 255, 0.16)",
  primaryInk: "#FFFFFF",
  accent: "#FFFFFF",
  accentSoft: "rgba(255, 255, 255, 0.16)",
  signal: "#BB232B",
  signalOnFill: "#FFFFFF",
  lime: "#BB232B",
  limeInk: "#FFFFFF",
  green: "#4ADE80",
  greenSoft: "rgba(74, 222, 128, 0.18)",
  amber: "#FBBF24",
  amberSoft: "rgba(251, 191, 36, 0.18)",
  red: "#FF9499",
  redSoft: "rgba(187, 35, 43, 0.34)",
  dangerBg: "#BB232B",
  dangerOnFill: "#FFFFFF",
  blue: "#FFFFFF",
  blueSoft: "rgba(255, 255, 255, 0.16)",
  neutral: "rgba(255, 255, 255, 0.80)",
  neutralSoft: "rgba(255, 255, 255, 0.12)",
  overlay: "rgba(10, 16, 56, 0.74)",
  dark: false,
};

export const DARK: Theme = {
  bg: "#0D1447",
  surface: "#141E66",
  surfaceSubtle: "#1A2780",
  headerBg: "#090E36",
  headerInk: "#FFFFFF",
  tabBg: "#090E36",
  border: "rgba(255, 255, 255, 0.18)",
  cardTopEdge: "rgba(255, 255, 255, 0.26)",
  ink: "#FFFFFF",
  sub: "rgba(255, 255, 255, 0.88)",
  muted: "rgba(255, 255, 255, 0.70)",
  placeholder: "rgba(255, 255, 255, 0.54)",
  primary: "#BB232B",
  primaryOnFill: "#FFFFFF",
  primarySoft: "rgba(255, 255, 255, 0.14)",
  primaryInk: "#FFFFFF",
  accent: "#FFFFFF",
  accentSoft: "rgba(255, 255, 255, 0.14)",
  signal: "#E02F38",
  signalOnFill: "#FFFFFF",
  lime: "#E02F38",
  limeInk: "#FFFFFF",
  green: "#4ADE80",
  greenSoft: "rgba(74, 222, 128, 0.16)",
  amber: "#FBBF24",
  amberSoft: "rgba(251, 191, 36, 0.16)",
  red: "#FF8A8F",
  redSoft: "rgba(187, 35, 43, 0.30)",
  dangerBg: "#BB232B",
  dangerOnFill: "#FFFFFF",
  blue: "#FFFFFF",
  blueSoft: "rgba(255, 255, 255, 0.14)",
  neutral: "rgba(255, 255, 255, 0.78)",
  neutralSoft: "rgba(255, 255, 255, 0.12)",
  overlay: "rgba(6, 10, 38, 0.78)",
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

/** Shared header and tab bar styling for Parent, Driver, and Staff navigators. */
export function tabScreenOptions(theme: Theme) {
  return {
    headerShown: true,
    headerStyle: {
      backgroundColor: theme.headerBg,
      borderBottomColor: theme.border,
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
    tabBarActiveTintColor: theme.primaryInk,
    tabBarInactiveTintColor: theme.muted,
    tabBarLabelStyle: {
      fontSize: 11,
      ...bold("600"),
    },
  } as const;
}

export type ThemeProviderProps = ComponentProps<typeof ThemeProvider>;
