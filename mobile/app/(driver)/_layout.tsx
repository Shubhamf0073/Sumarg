import { Tabs } from "expo-router";
import { CrewTripLocationSync } from "../../src/driver/CrewTripLocationSync";
import { t, useLang } from "../../src/i18n";
import { tabIcon } from "../../src/ui/tabIcon";
import { tabScreenOptions, useTheme } from "../../src/ui/theme";

/** Driver/attendant tab set (mirrors the demo's driver bar). */
export default function DriverLayout() {
  useLang();
  const theme = useTheme();
  return (
    <>
      <CrewTripLocationSync />
      <Tabs screenOptions={tabScreenOptions(theme)}>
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
    </>
  );
}
