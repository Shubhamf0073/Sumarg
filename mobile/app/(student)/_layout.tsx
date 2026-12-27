import { Tabs } from "expo-router";
import { useEffect } from "react";
import { registerPushToken } from "../../src/api/auth";
import { useFeatures, useInstitutionKind } from "../../src/features";
import { t, useLang } from "../../src/i18n";
import { tabIcon } from "../../src/ui/tabIcon";
import { tabScreenOptions, useTheme } from "../../src/ui/theme";

/** Student 3-tab console (`Home · Bus Pass · Notices`, ADR A40/A41). */
export default function StudentLayout() {
  useLang();
  useFeatures();
  useInstitutionKind();
  const theme = useTheme();

  useEffect(() => {
    void registerPushToken();
  }, []);

  return (
    <Tabs screenOptions={tabScreenOptions(theme)}>
      <Tabs.Screen
        name="student-home"
        options={{ title: t("tab.home"), tabBarIcon: tabIcon("home") }}
      />
      <Tabs.Screen
        name="student-pass"
        options={{ title: t("student.tab.pass"), tabBarIcon: tabIcon("card") }}
      />
      <Tabs.Screen
        name="student-notices"
        options={{ title: t("student.tab.notices"), tabBarIcon: tabIcon("notifications") }}
      />
      <Tabs.Screen
        name="student-tracking"
        options={{ href: null, title: t("tab.tracking") }}
      />
    </Tabs>
  );
}
