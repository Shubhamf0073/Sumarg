import Ionicons from "@expo/vector-icons/Ionicons";
import { router } from "expo-router";
import { StyleSheet, View } from "react-native";
import { useHome } from "../../src/api/parent";
import { useInstitutionKind } from "../../src/features";
import { instKey, t, tk } from "../../src/i18n";
import { tripStateKey } from "../../src/parent/format";
import { Avatar, Card, Empty, H, Page, StatusPill, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { type Tone, useTheme } from "../../src/ui/theme";

const STATUS_TONE: Record<string, Tone> = {
  "trip.absent": "amber",
  "trip.onBoard": "green",
  "trip.alighted": "green",
  "trip.running": "blue",
  "trip.cancelled": "red",
};

/** My children (from home's list, no extra call); a tap opens the child's card. */
export default function Children() {
  const theme = useTheme();
  const kind = useInstitutionKind();
  const q = useHome();
  const children = q.data?.children ?? [];
  return (
    <Page q={q} hasData={Boolean(q.data)}>
      {children.length === 0 ? (
        <Empty text={instKey("home.noChildren", kind)} icon="people-outline" />
      ) : null}
      {children.map((c) => {
        const primaryTrip =
          (c.trips ?? []).find((tr) => tr.status === "started") ?? (c.trips ?? [])[0] ?? null;
        const key = primaryTrip ? tripStateKey(primaryTrip) : null;
        const pillTone: Tone = key ? (STATUS_TONE[key] ?? "neutral") : "neutral";
        return (
          <Card
            key={c.id}
            onPress={() =>
              router.push({ pathname: "/(parent)/child/[id]", params: { id: String(c.id) } })
            }
          >
            <View style={s.row}>
              <Avatar name={c.name} tone={primaryTrip?.status === "started" ? "blue" : "primary"} />
              <View style={s.grow}>
                <H>{c.name}</H>
                <Text style={[st.sub, { color: theme.sub }]}>
                  {`${tk("inst.classLabel", kind)}: ${c.class_name} ${c.section}`.trim()}
                </Text>
                {key ? (
                  <View style={st.pillWrap}>
                    <StatusPill label={t(key)} tone={pillTone} />
                  </View>
                ) : null}
              </View>
              <Ionicons name="chevron-forward" size={18} color={theme.muted} />
            </View>
          </Card>
        );
      })}
    </Page>
  );
}

const st = StyleSheet.create({
  sub: { fontSize: 13, marginTop: 1 },
  pillWrap: { marginTop: 6 },
});
