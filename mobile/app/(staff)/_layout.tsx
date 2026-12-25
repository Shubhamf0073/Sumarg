import { Tabs } from "expo-router";
import { useEffect } from "react";
import { registerPushToken } from "../../src/api/auth";
import { t, useLang } from "../../src/i18n";
import { tabIcon } from "../../src/ui/tabIcon";
import { tabScreenOptions, useTheme } from "../../src/ui/theme";

/** Staff tab set (owner, admin, transport manager; M8R.27): the alerts inbox and More. The rest is the portal's. */
export default function StaffLayout() {
  useLang(); // tab titles follow a language change
  const theme = useTheme();

  // After sign-in and on every start with a stored session: high and critical alerts are pushed to this install.
  useEffect(() => {
    void registerPushToken();
  }, []);

  return (
    <Tabs screenOptions={tabScreenOptions(theme)}>
      <Tabs.Screen
        name="staff-alerts"
        options={{ title: t("tab.alerts"), tabBarIcon: tabIcon("warning") }}
      />
      <Tabs.Screen
        name="staff-more"
        options={{ title: t("tab.more"), tabBarIcon: tabIcon("ellipsis-horizontal") }}
      />
    </Tabs>
  );
}
