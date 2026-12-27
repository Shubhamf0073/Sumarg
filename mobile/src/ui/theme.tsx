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
  bg: "#F6F8FC",
  surface: "#FFFFFF",
  surfaceSubtle: "#EEF1F8",
  headerBg: "#FFFFFF",
  headerInk: "#0C1226",
  tabBg: "#FFFFFF",
  border: "#DFE4F0",
  cardTopEdge: "#DFE4F0",
  ink: "#0C1226",
  sub: "#3B4461",
  muted: "#616B8A",
  placeholder: "#828CA8",
  primary: "#20309A",
  primaryOnFill: "#FFFFFF",
  primarySoft: "#EAEFFD",
  primaryInk: "#20309A",
  accent: "#20309A",
  accentSoft: "#EAEFFD",
  signal: "#BB232B",
  signalOnFill: "#FFFFFF",
  lime: "#BB232B",
  limeInk: "#FFFFFF",
  green: "#137A3E",
  greenSoft: "#EAF7EF",
  amber: "#A16207",
  amberSoft: "#FEF6E4",
  red: "#BB232B",
  redSoft: "#FDF0F0",
  dangerBg: "#BB232B",
  dangerOnFill: "#FFFFFF",
  blue: "#20309A",
  blueSoft: "#EAEFFD",
  neutral: "#616B8A",
  neutralSoft: "#EEF1F8",
  overlay: "rgba(12, 18, 38, 0.52)",
  dark: false,
};

export const DARK: Theme = {
  bg: "#070A14",
  surface: "#0E1324",
  surfaceSubtle: "#161D35",
  headerBg: "#0A0E1C",
  headerInk: "#F8FAFF",
  tabBg: "#0A0E1C",
  border: "#222C4D",
  cardTopEdge: "#313F6B",
  ink: "#F8FAFF",
  sub: "#C3CBE0",
  muted: "#8591AD",
  placeholder: "#606D8C",
  primary: "#2B3FBF",
  primaryOnFill: "#FFFFFF",
  primarySoft: "#141E42",
  primaryInk: "#7B96FF",
  accent: "#7B96FF",
  accentSoft: "#141E42",
  signal: "#EE4B4B",
  signalOnFill: "#FFFFFF",
  lime: "#EE4B4B",
  limeInk: "#FFFFFF",
  green: "#4ADE80",
  greenSoft: "#0F291C",
  amber: "#FBBF24",
  amberSoft: "#251D0C",
  red: "#FF7B7B",
  redSoft: "#2A1217",
  dangerBg: "#C92A2A",
  dangerOnFill: "#FFFFFF",
  blue: "#7B96FF",
  blueSoft: "#141E42",
  neutral: "#9CA3AF",
  neutralSoft: "#161D35",
  overlay: "rgba(7, 10, 20, 0.78)",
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
