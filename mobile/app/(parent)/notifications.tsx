import Ionicons from "@expo/vector-icons/Ionicons";
import { router } from "expo-router";
import { StyleSheet, View } from "react-native";
import { useNotifications } from "../../src/api/parent";
import { deepLink, istDate, istTime } from "../../src/parent/format";
import { Button, Card, Empty, H, type IoniconName, Line, Page, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { type Tone, toneColors, useTheme } from "../../src/ui/theme";

function notifVisual(data: Record<string, unknown>): { icon: IoniconName; tone: Tone } {
  switch (data.screen) {
    case "tracking":
      return { icon: "locate-outline", tone: "blue" };
    case "trip":
      return { icon: "bus-outline", tone: "green" };
    case "child":
      return { icon: "person-outline", tone: "primary" };
    case "requests":
      return { icon: "chatbox-ellipses-outline", tone: "amber" };
    default:
      return { icon: "notifications-outline", tone: "neutral" };
  }
}

/** My pushes of the last 30 days, newest first; a tap follows the push's deep link. */
export default function Notifications() {
  const theme = useTheme();
  const q = useNotifications();
  const items = q.data?.pages.flatMap((p) => p.items ?? []) ?? [];

  return (
    <Page q={q} hasData={Boolean(q.data)}>
      {items.length === 0 ? <Empty text="notif.empty" icon="notifications-off-outline" /> : null}
      {items.map((n) => {
        const link = deepLink(n.data);
        const visual = notifVisual(n.data);
        const palette = toneColors(theme, visual.tone);
        return (
          <Card
            key={n.id}
            onPress={
              link ? () => router.push(link as Parameters<typeof router.push>[0]) : undefined
            }
          >
            <View style={styles.row}>
              <View style={[styles.iconBox, { backgroundColor: palette.bg }]}>
                <Ionicons name={visual.icon} size={18} color={palette.fg} />
              </View>
              <View style={s.grow}>
                <View style={styles.header}>
                  <View style={s.grow}>
                    <H>{n.title}</H>
                  </View>
                  <Text style={[s.time, styles.date, { color: theme.muted }]}>
                    {istDate(n.at)} · {istTime(n.at)}
                  </Text>
                </View>
                <Line tone="sub">{n.body}</Line>
              </View>
              {link ? <Ionicons name="chevron-forward" size={16} color={theme.muted} /> : null}
            </View>
          </Card>
        );
      })}
      {q.hasNextPage ? (
        <Button
          kind="soft"
          icon="chevron-down-outline"
          label="notif.more"
          busy={q.isFetchingNextPage}
          onPress={() => void q.fetchNextPage()}
        />
      ) : null}
    </Page>
  );
}

const styles = StyleSheet.create({
  row: { flexDirection: "row", alignItems: "flex-start", gap: 12 },
  iconBox: {
    width: 38,
    height: 38,
    borderRadius: 10,
    alignItems: "center",
    justifyContent: "center",
    marginTop: 2,
  },
  header: {
    flexDirection: "row",
    justifyContent: "space-between",
    alignItems: "flex-start",
    gap: 8,
  },
  date: { fontSize: 12, marginTop: 2 },
});
