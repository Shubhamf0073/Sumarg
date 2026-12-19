import { Tabs } from "expo-router";
import { t } from "../../src/i18n";
import { tabIcon } from "../../src/ui/tabIcon";

/** Driver/attendant tab set (mirrors the demo's driver bar). */
export default function DriverLayout() {
  return (
    <Tabs screenOptions={{ headerShown: true, tabBarActiveTintColor: "#1463ff" }}>
      <Tabs.Screen
        name="driver-home"
        options={{ title: t("tab.home"), tabBarIcon: tabIcon("home") }}
      />
      <Tabs.Screen name="trip" options={{ title: t("tab.trip"), tabBarIcon: tabIcon("bus") }} />
      <Tabs.Screen
        name="incidents"
        options={{ title: t("tab.incidents"), tabBarIcon: tabIcon("warning") }}
      />
      <Tabs.Screen
        name="messages"
        options={{ title: t("tab.messages"), tabBarIcon: tabIcon("chatbubbles") }}
      />
      <Tabs.Screen
        name="driver-more"
        options={{ title: t("tab.more"), tabBarIcon: tabIcon("ellipsis-horizontal") }}
      />
    </Tabs>
  );
}
