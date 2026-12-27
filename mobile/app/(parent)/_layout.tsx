import Ionicons from "@expo/vector-icons/Ionicons";
import { router, Tabs } from "expo-router";
import { useEffect } from "react";
import { Pressable } from "react-native";
import { registerPushToken } from "../../src/api/auth";
import { useFeatures, useInstitutionKind } from "../../src/features";
import { t, tk, useLang } from "../../src/i18n";
import { tabIcon } from "../../src/ui/tabIcon";
import { tabScreenOptions, useTheme } from "../../src/ui/theme";

/** Detail screens live in the parent group but not in the tab bar. */
const HIDDEN = ["child/[id]", "trip/[id]", "absence", "requests", "request-new"] as const;
const HIDDEN_TITLES = {
  "child/[id]": "child.title",
  "trip/[id]": "tripView.title",
  absence: "absence.title",
  requests: "requests.title",
  "request-new": "requests.new",
} as const;

/** Parent tab set (mirrors the demo's parentA bar). */
export default function ParentLayout() {
  useLang(); // tab titles follow a language change
  const features = useFeatures();
  const kind = useInstitutionKind();
  const theme = useTheme();

  // After sign-in and on every start with a stored session: FCM rotates tokens, the server keeps the newest.
  useEffect(() => {
    void registerPushToken();
  }, []);

  const backButton = () => (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={t("common.back")}
      onPress={() =>
        typeof router.canGoBack === "function" && router.canGoBack()
          ? router.back()
          : router.replace("/(parent)/parent-home")
      }
      style={({ pressed }) => ({
        width: 48,
        height: 48,
        alignItems: "center",
        justifyContent: "center",
        marginLeft: 4,
        opacity: pressed ? 0.65 : 1,
      })}
    >
      <Ionicons name="chevron-back" size={24} color={theme.headerInk} />
    </Pressable>
  );

  return (
    <Tabs backBehavior="history" screenOptions={tabScreenOptions(theme)}>
      <Tabs.Screen
        name="parent-home"
        options={{ title: t("tab.home"), tabBarIcon: tabIcon("home") }}
      />
      <Tabs.Screen
        name="children"
        options={{ title: tk("tab.children", kind), tabBarIcon: tabIcon("people") }}
      />
      <Tabs.Screen
        name="tracking"
        options={{
          title: t("tab.tracking"),
          tabBarIcon: tabIcon("map"),
          href: features.live_location ? undefined : null,
        }}
      />
      <Tabs.Screen
        name="notifications"
        options={{ title: t("tab.notifications"), tabBarIcon: tabIcon("notifications") }}
      />
      <Tabs.Screen
        name="parent-more"
        options={{ title: t("tab.more"), tabBarIcon: tabIcon("ellipsis-horizontal") }}
      />
      {HIDDEN.map((name) => (
        <Tabs.Screen
          key={name}
          name={name}
          options={{
            href: null,
            title: tk(HIDDEN_TITLES[name], kind),
            headerLeft: backButton,
          }}
        />
      ))}
    </Tabs>
  );
}
