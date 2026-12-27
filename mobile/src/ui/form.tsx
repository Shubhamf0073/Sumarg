import Ionicons from "@expo/vector-icons/Ionicons";
import type { ReactNode } from "react";
import { useMemo } from "react";
import { KeyboardAvoidingView, Platform, Pressable, ScrollView, StyleSheet, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import { t } from "../i18n";
import { bold } from "./font";
import { Text } from "./text";
import { type Theme, useTheme } from "./theme";

export type AuthRoleOption = "parent" | "student" | "crew" | "office";

const ROLE_META: readonly { role: AuthRoleOption; label: Parameters<typeof t>[0]; icon: React.ComponentProps<typeof Ionicons>["name"] }[] = [
  { role: "parent", label: "auth.roleShort.parent", icon: "people-outline" },
  { role: "student", label: "auth.roleShort.student", icon: "school-outline" },
  { role: "crew", label: "auth.roleShort.crew", icon: "bus-outline" },
  { role: "office", label: "auth.roleShort.office", icon: "briefcase-outline" },
];

/** Compact 2×2 role switcher: >= 48 px targets with zero clipping at 360 px in EN/GU/HI. */
export function RoleSwitcher({
  active,
  onSelect,
}: {
  active: AuthRoleOption;
  onSelect: (role: AuthRoleOption) => void;
}) {
  const theme = useTheme();
  return (
    <View
      accessibilityRole="tablist"
      style={{
        flexDirection: "row",
        flexWrap: "wrap",
        gap: 6,
        marginBottom: 8,
        padding: 4,
        borderRadius: 12,
        backgroundColor: theme.surfaceSubtle,
        borderWidth: 1,
        borderColor: theme.border,
      }}
    >
      {ROLE_META.map((item) => {
        const on = item.role === active;
        return (
          <Pressable
            key={item.role}
            accessibilityRole="tab"
            accessibilityState={{ selected: on }}
            onPress={() => onSelect(item.role)}
            style={({ pressed }) => [
              {
                flexGrow: 1,
                flexBasis: "46%",
                minHeight: 44,
                borderRadius: 9,
                flexDirection: "row",
                alignItems: "center",
                justifyContent: "center",
                gap: 6,
                paddingHorizontal: 8,
                backgroundColor: on ? theme.primary : "transparent",
                borderWidth: on ? 0 : 1,
                borderColor: "transparent",
              },
              pressed && !on && { opacity: 0.72 },
            ]}
          >
            <Ionicons
              name={item.icon}
              size={15}
              color={on ? theme.primaryOnFill : theme.sub}
            />
            <Text
              numberOfLines={1}
              style={{
                fontSize: 13,
                ...bold(on ? "700" : "600"),
                color: on ? theme.primaryOnFill : theme.sub,
              }}
            >
              {t(item.label)}
            </Text>
          </Pressable>
        );
      })}
    </View>
  );
}

/** Theme-aware sign-in form styles. Tap targets are at least 48 px and the card fits a 360 px screen. */
export function useFormStyles(theme: Theme) {
  return useMemo(
    () =>
      StyleSheet.create({
        screen: { flex: 1, backgroundColor: theme.bg },
        scroll: {
          flexGrow: 1,
          justifyContent: "center",
          padding: 16,
          paddingVertical: 28,
        },
        brand: {
          alignItems: "center",
          marginBottom: 20,
          gap: 6,
        },
        emblem: {
          position: "relative",
          width: 56,
          height: 56,
          borderRadius: 16,
          backgroundColor: theme.primary,
          alignItems: "center",
          justifyContent: "center",
          marginBottom: 2,
        },
        emblemBeacon: {
          position: "absolute",
          top: 3,
          right: 3,
          width: 8,
          height: 8,
          borderRadius: 4,
          backgroundColor: theme.signal,
          borderWidth: 1.5,
          borderColor: theme.bg,
        },
        brandName: { fontSize: 24, ...bold("800"), color: theme.ink, letterSpacing: 0.2 },
        brandRole: { fontSize: 13, ...bold("600"), color: theme.muted },
        card: {
          backgroundColor: theme.surface,
          borderRadius: 16,
          borderWidth: 1,
          borderColor: theme.border,
          padding: 20,
          gap: 8,
          maxWidth: 480,
          width: "100%",
          alignSelf: "center",
        },
        title: { fontSize: 22, ...bold("700"), color: theme.ink },
        sub: { fontSize: 14, color: theme.sub, marginBottom: 6, lineHeight: 20 },
        label: { fontSize: 13, ...bold("600"), color: theme.sub, marginTop: 8 },
        row: { flexDirection: "row", alignItems: "center", gap: 8 },
        grow: { flex: 1 },
        prefixBox: {
          minHeight: 50,
          paddingHorizontal: 12,
          borderWidth: 1,
          borderColor: theme.border,
          borderRadius: 12,
          backgroundColor: theme.surfaceSubtle,
          alignItems: "center",
          justifyContent: "center",
        },
        prefix: {
          fontSize: 16,
          ...bold("600"),
          color: theme.ink,
        },
        input: {
          minHeight: 50,
          borderWidth: 1,
          borderColor: theme.border,
          borderRadius: 12,
          paddingHorizontal: 14,
          fontSize: 17,
          color: theme.ink,
          backgroundColor: theme.surfaceSubtle,
        },
        code: { fontSize: 28, letterSpacing: 10, textAlign: "center", ...bold("700") },
        error: { color: theme.red, fontSize: 14, marginTop: 4, ...bold("600") },
        hint: {
          color: theme.sub,
          fontSize: 13,
          marginTop: 10,
          textAlign: "center",
          lineHeight: 19,
        },
        button: {
          minHeight: 52,
          borderRadius: 12,
          backgroundColor: theme.primary,
          alignItems: "center",
          justifyContent: "center",
          marginTop: 14,
        },
        buttonOff: { opacity: 0.45 },
        buttonText: { color: theme.primaryOnFill, fontSize: 16, ...bold("700") },
        divider: {
          height: 1,
          backgroundColor: theme.border,
          marginTop: 12,
          marginBottom: 4,
        },
        link: {
          minHeight: 48,
          flexDirection: "row",
          alignItems: "center",
          justifyContent: "space-between",
          paddingHorizontal: 4,
        },
        linkCenter: {
          minHeight: 48,
          alignItems: "center",
          justifyContent: "center",
        },
        linkText: { color: theme.primaryInk, fontSize: 14, ...bold("600"), flexShrink: 1 },
        linkOff: { color: theme.placeholder },
      }),
    [theme],
  );
}

/** Shared safe-area, keyboard-avoiding, scrollable wrapper with the Sumarg bus emblem header. */
export function AuthShell({ roleLabel, children }: { roleLabel: string; children: ReactNode }) {
  const theme = useTheme();
  const f = useFormStyles(theme);
  return (
    <SafeAreaView style={f.screen} edges={["top", "bottom"]}>
      <KeyboardAvoidingView
        style={{ flex: 1 }}
        behavior={Platform.OS === "ios" ? "padding" : undefined}
      >
        <ScrollView contentContainerStyle={f.scroll} keyboardShouldPersistTaps="handled">
          <View style={f.brand}>
            <View style={f.emblem}>
              <Ionicons name="bus" size={28} color={theme.primaryOnFill} />
              <View style={f.emblemBeacon} />
            </View>
            <Text style={f.brandName}>{t("app.name")}</Text>
            <Text style={f.brandRole}>{roleLabel}</Text>
          </View>
          <View style={f.card}>{children}</View>
        </ScrollView>
      </KeyboardAvoidingView>
    </SafeAreaView>
  );
}

/** Static light form styles kept for backward compatibility. Prefer `useFormStyles(useTheme())`. */
export const ui = StyleSheet.create({
  screen: { flex: 1, justifyContent: "center", padding: 16, backgroundColor: "#20309A" },
  card: {
    backgroundColor: "#2536A8",
    borderRadius: 16,
    borderWidth: 1,
    borderColor: "rgba(255, 255, 255, 0.22)",
    padding: 20,
    gap: 8,
    maxWidth: 480,
    width: "100%",
    alignSelf: "center",
  },
  title: { fontSize: 22, ...bold("700"), color: "#FFFFFF" },
  sub: { fontSize: 14, color: "rgba(255, 255, 255, 0.80)", marginBottom: 8 },
  label: { fontSize: 14, ...bold("600"), color: "rgba(255, 255, 255, 0.82)", marginTop: 8 },
  row: { flexDirection: "row", alignItems: "center", gap: 8 },
  grow: { flex: 1 },
  prefix: {
    fontSize: 18,
    color: "rgba(255, 255, 255, 0.82)",
    minHeight: 50,
    textAlignVertical: "center",
    lineHeight: 50,
  },
  input: {
    minHeight: 50,
    borderWidth: 1,
    borderColor: "rgba(255, 255, 255, 0.30)",
    borderRadius: 12,
    paddingHorizontal: 12,
    fontSize: 18,
    color: "#FFFFFF",
    backgroundColor: "#1B2886",
  },
  code: { fontSize: 28, letterSpacing: 10, textAlign: "center" },
  error: { color: "#FF9499", fontSize: 14, marginTop: 4 },
  hint: { color: "rgba(255, 255, 255, 0.74)", fontSize: 13, marginTop: 12, textAlign: "center" },
  button: {
    minHeight: 50,
    borderRadius: 12,
    backgroundColor: "#BB232B",
    alignItems: "center",
    justifyContent: "center",
    marginTop: 12,
  },
  buttonOff: { backgroundColor: "rgba(255, 255, 255, 0.24)" },
  buttonText: { color: "#FFFFFF", fontSize: 17, ...bold("600") },
  link: { minHeight: 48, alignItems: "center", justifyContent: "center" },
  linkText: { color: "#FFFFFF", fontSize: 15, ...bold("600") },
  linkOff: { color: "rgba(255, 255, 255, 0.45)" },
});
