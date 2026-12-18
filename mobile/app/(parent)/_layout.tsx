import { Tabs } from "expo-router";
import { useEffect } from "react";
import { registerPushToken } from "../../src/api/auth";
import { LIVE_LOCATION_ENABLED } from "../../src/features";
import { t, useLang } from "../../src/i18n";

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

  // After sign-in and on every start with a stored session: FCM rotates tokens, the server keeps the newest.
  useEffect(() => {
    void registerPushToken();
  }, []);

  return (
    <Tabs screenOptions={{ headerShown: true, tabBarActiveTintColor: "#1463ff" }}>
      <Tabs.Screen name="parent-home" options={{ title: t("tab.home") }} />
      <Tabs.Screen name="children" options={{ title: t("tab.children") }} />
      <Tabs.Screen
        name="tracking"
        options={{ title: t("tab.tracking"), href: LIVE_LOCATION_ENABLED ? undefined : null }}
      />
      <Tabs.Screen name="notifications" options={{ title: t("tab.notifications") }} />
      <Tabs.Screen name="parent-more" options={{ title: t("tab.more") }} />
      {HIDDEN.map((name) => (
        <Tabs.Screen
          key={name}
          name={name}
          options={{ href: null, title: t(HIDDEN_TITLES[name]) }}
        />
      ))}
    </Tabs>
  );
}
