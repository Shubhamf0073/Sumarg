import Ionicons from "@expo/vector-icons/Ionicons";
import { router } from "expo-router";
import { StyleSheet, View } from "react-native";
import { useRequests } from "../../src/api/parent";
import { t } from "../../src/i18n";
import { istDate } from "../../src/parent/format";
import { Button, Card, Empty, H, Line, Page, StatusPill, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { type Tone, useTheme } from "../../src/ui/theme";

const STATUS_TONE: Record<string, Tone> = {
  open: "amber",
  approved: "green",
  rejected: "red",
  closed: "neutral",
};

/** My children's requests of the last 90 days, whichever guardian sent them; the school answers in the portal. */
export default function Requests() {
  const theme = useTheme();
  const q = useRequests();
  const items = q.data?.items ?? [];
  return (
    <Page q={q} hasData={Boolean(q.data)}>
      <Button
        icon="add-circle-outline"
        label="requests.new"
        onPress={() => router.push("/(parent)/request-new")}
      />
      {items.length === 0 ? <Empty text="requests.empty" icon="chatbox-ellipses-outline" /> : null}
      {items.map((r) => {
        const tone: Tone = STATUS_TONE[r.status] ?? "neutral";
        return (
          <Card key={r.id} accent={tone}>
            <View style={styles.header}>
              <View style={s.grow}>
                <H>{t(`reqKind.${r.kind}`)}</H>
              </View>
              <StatusPill label={t(`reqStatus.${r.status}`)} tone={tone} />
            </View>
            <Text style={{ color: theme.muted, fontSize: 13 }}>
              {r.student_name ?? ""} · {istDate(r.created_at)} · {r.sent_by}
            </Text>
            {typeof r.details.stop_name === "string" ? <Line>{r.details.stop_name}</Line> : null}
            {typeof r.details.name === "string" ? <Line>{r.details.name}</Line> : null}
            {typeof r.details.note === "string" ? <Line tone="sub">{r.details.note}</Line> : null}
            {r.response ? (
              <View
                style={[
                  styles.responseBox,
                  { backgroundColor: theme.primarySoft, borderColor: theme.primary },
                ]}
              >
                <Ionicons name="chatbubble-ellipses-outline" size={16} color={theme.primaryInk} />
                <View style={s.grow}>
                  <Line tone="primary">{r.response}</Line>
                </View>
              </View>
            ) : null}
          </Card>
        );
      })}
    </Page>
  );
}

const styles = StyleSheet.create({
  header: { flexDirection: "row", justifyContent: "space-between", alignItems: "center", gap: 8 },
  responseBox: {
    flexDirection: "row",
    alignItems: "flex-start",
    gap: 8,
    padding: 12,
    borderRadius: 12,
    borderLeftWidth: 3,
    marginTop: 4,
  },
});
