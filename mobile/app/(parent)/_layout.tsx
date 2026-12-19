import { Tabs } from "expo-router";
import { useEffect } from "react";
import { registerPushToken } from "../../src/api/auth";
import { useFeatures } from "../../src/features";
import { t, useLang } from "../../src/i18n";
import { tabIcon } from "../../src/ui/tabIcon";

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

  // After sign-in and on every start with a stored session: FCM rotates tokens, the server keeps the newest.
  useEffect(() => {
    void registerPushToken();
  }, []);

  return (
    <Tabs screenOptions={{ headerShown: true, tabBarActiveTintColor: "#1463ff" }}>
      <Tabs.Screen
        name="parent-home"
        options={{ title: t("tab.home"), tabBarIcon: tabIcon("home") }}
      />
      <Tabs.Screen
        name="children"
        options={{ title: t("tab.children"), tabBarIcon: tabIcon("people") }}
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
          options={{ href: null, title: t(HIDDEN_TITLES[name]) }}
        />
      ))}
    </Tabs>
  );
}
