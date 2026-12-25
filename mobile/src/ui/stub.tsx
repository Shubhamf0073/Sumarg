import Ionicons from "@expo/vector-icons/Ionicons";
import { StyleSheet, View } from "react-native";
import { type StringKey, t } from "../i18n";
import { bold } from "./font";
import type { IoniconName } from "./kit";
import { Text } from "./text";
import { useTheme } from "./theme";

/** Placeholder body for tab screens until the matching mobile-screen task lands. */
export function Stub({
  title,
  icon = "chatbubbles-outline",
}: {
  title: StringKey;
  icon?: IoniconName;
}) {
  const theme = useTheme();
  return (
    <View style={[styles.box, { backgroundColor: theme.bg }]}>
      <View style={[styles.card, { backgroundColor: theme.surface, borderColor: theme.border }]}>
        <View style={[styles.badge, { backgroundColor: theme.primarySoft }]}>
          <Ionicons name={icon} size={28} color={theme.primaryInk} />
        </View>
        <Text style={[styles.title, { color: theme.ink }]}>{t(title)}</Text>
        <Text style={[styles.sub, { color: theme.sub }]}>{t("common.comingSoon")}</Text>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  box: { flex: 1, alignItems: "center", justifyContent: "center", padding: 20 },
  card: {
    width: "100%",
    maxWidth: 360,
    borderRadius: 20,
    borderWidth: 1,
    padding: 28,
    alignItems: "center",
    gap: 10,
  },
  badge: {
    width: 60,
    height: 60,
    borderRadius: 18,
    alignItems: "center",
    justifyContent: "center",
    marginBottom: 4,
  },
  title: { fontSize: 20, ...bold("700"), textAlign: "center" },
  sub: { fontSize: 14, textAlign: "center" },
});
