import Ionicons from "@expo/vector-icons/Ionicons";
import { router } from "expo-router";
import { Pressable, StyleSheet, View } from "react-native";
import { type TodayTrip, useHome, useMarkRead, useSetLanguage } from "../../src/api/parent";
import { useFeatures, useInstitutionKind } from "../../src/features";
import { instKey, LANG_NAMES, t, tf, tk } from "../../src/i18n";
import { istDate, istTime } from "../../src/parent/format";
import { useLangSuggestion } from "../../src/parent/langPrompt";
import { resolveStage } from "../../src/student/format";
import { bold } from "../../src/ui/font";
import {
  Avatar,
  Button,
  Card,
  Empty,
  H,
  Line,
  Page,
  Section,
  StatusPill,
  s,
} from "../../src/ui/kit";
import { JourneyStepper, RideStatStrip, stagePresentation } from "../../src/ui/ride";
import { Text } from "../../src/ui/text";
import { toneColors, useTheme } from "../../src/ui/theme";

function TripLeg({ trip }: { trip: TodayTrip }) {
  const theme = useTheme();
  const kind = useInstitutionKind();
  const stage = resolveStage(trip);
  const meta = stagePresentation(stage);
  const live = useFeatures().live_location && trip.status === "started" && !trip.absent;
  const busText = [trip.bus_label, trip.bus_reg_no].filter(Boolean).join(" · ");

  return (
    <View style={[st.tripRow, { borderTopColor: theme.border }]}>
      <View style={st.tripHeader}>
        <View style={st.dirTag}>
          <Ionicons
            name={trip.direction === "to_school" ? "sunny-outline" : "home-outline"}
            size={14}
            color={theme.sub}
          />
          <Text style={[st.dirText, { color: theme.sub }]}>
            {tk(trip.direction === "to_school" ? "dir.to_school" : "dir.from_school", kind)}
          </Text>
        </View>
        <StatusPill label={t(meta.labelKey)} tone={meta.tone} pulse={meta.pulse} />
      </View>

      <Text style={[st.routeTitle, { color: theme.ink }]}>
        {`${trip.route.code} · ${trip.route.name}`}
      </Text>

      {busText ? (
        <View style={st.metaRow}>
          <Ionicons name="bus-outline" size={14} color={theme.muted} />
          <Text style={[st.metaText, { color: theme.ink }]}>{busText}</Text>
        </View>
      ) : null}

      {trip.driver_name ? (
        <View style={st.metaRow}>
          <Ionicons name="person-outline" size={14} color={theme.muted} />
          <Text style={[st.metaText, { color: theme.sub }]}>
            {tf("ride.driverLabel", { name: trip.driver_name })}
          </Text>
        </View>
      ) : null}

      <JourneyStepper trip={trip} />

      {live ? (
        <Button
          compact
          icon="navigate-outline"
          label="home.trackBus"
          onPress={() =>
            router.push({
              pathname: "/(parent)/tracking",
              params: { route_id: String(trip.route.id) },
            })
          }
        />
      ) : trip.trip_id && trip.status !== "scheduled" ? (
        <Button
          compact
          kind="soft"
          icon="git-commit-outline"
          label="home.viewTrip"
          onPress={() =>
            router.push({ pathname: "/(parent)/trip/[id]", params: { id: String(trip.trip_id) } })
          }
        />
      ) : null}
    </View>
  );
}

export default function ParentHome() {
  const theme = useTheme();
  const kind = useInstitutionKind();
  const q = useHome();
  const read = useMarkRead();
  const setLang = useSetLanguage();
  const home = q.data;
  const { offer, done } = useLangSuggestion(home?.language);
  const children = home?.children ?? [];
  const announcements = home?.announcements ?? [];
  const infoPalette = toneColors(theme, "primary");
  const activeTripCount = children.reduce(
    (sum, c) =>
      sum +
      (c.trips ?? []).filter((tr) => {
        const stg = resolveStage(tr);
        return stg === "in_transit" || stg === "boarded";
      }).length,
    0,
  );
  const unread = home?.unread_notifications ?? 0;

  return (
    <Page q={q} hasData={Boolean(home)}>
      {offer && home ? (
        <Card accent="primary">
          <View style={s.row}>
            <View style={[st.iconCircle, { backgroundColor: infoPalette.bg }]}>
              <Ionicons name="language-outline" size={18} color={infoPalette.fg} />
            </View>
            <View style={s.grow}>
              <Line>{tf("home.langOffer", { lang: LANG_NAMES[offer] })}</Line>
            </View>
          </View>
          <View style={s.row}>
            <View style={s.grow}>
              <Button
                compact
                label="home.langUse"
                busy={setLang.isPending}
                onPress={() => setLang.mutate(offer, { onSuccess: done })}
              />
            </View>
            <View style={s.grow}>
              <Button compact kind="outline" label="home.langKeep" onPress={done} />
            </View>
          </View>
        </Card>
      ) : null}

      {children.length > 0 ? (
        <RideStatStrip
          items={[
            { label: t("ride.stat.children"), value: children.length, tone: "primary" },
            {
              label: t("ride.stat.activeTrips"),
              value: activeTripCount,
              tone: activeTripCount > 0 ? "blue" : "neutral",
            },
            {
              label: t("ride.stat.unread"),
              value: unread,
              tone: unread > 0 ? "amber" : "neutral",
            },
          ]}
        />
      ) : null}

      {children.length === 0 ? (
        <Empty text={instKey("home.noChildren", kind)} icon="people-outline" />
      ) : null}

      {children.map((c) => {
        const running = (c.trips ?? []).some((tr) => {
          const stg = resolveStage(tr);
          return stg === "in_transit" || stg === "boarded";
        });
        return (
          <Card key={c.id} accent={running ? "blue" : undefined}>
            <Pressable
              accessibilityRole="button"
              onPress={() =>
                router.push({ pathname: "/(parent)/child/[id]", params: { id: String(c.id) } })
              }
              style={({ pressed }) => [s.row, st.childHeader, pressed && s.pressed]}
            >
              <Avatar name={c.name} tone={running ? "blue" : "primary"} size={46} />
              <View style={s.grow}>
                <H>{c.name}</H>
                <Text style={[st.classText, { color: theme.sub }]}>
                  {`${tk("inst.classLabel", kind)}: ${c.class_name} ${c.section}`.trim()}
                </Text>
              </View>
              <Ionicons name="chevron-forward" size={18} color={theme.muted} />
            </Pressable>

            {(c.trips ?? []).length === 0 ? <Line tone="sub">{t("home.noRoute")}</Line> : null}
            {(c.trips ?? []).map((trip) => (
              <TripLeg key={trip.direction} trip={trip} />
            ))}

            <View style={[st.cardFoot, { borderTopColor: theme.border }]}>
              <Button
                compact
                kind="outline"
                icon="calendar-outline"
                label="home.markAbsent"
                onPress={() =>
                  router.push({
                    pathname: "/(parent)/absence",
                    params: { student_id: String(c.id) },
                  })
                }
              />
            </View>
          </Card>
        );
      })}

      {announcements.length ? <Section title="home.announcements" /> : null}
      {announcements.map((a) => (
        <Card key={a.id} accent="amber">
          <View style={s.row}>
            <View style={[st.iconCircle, { backgroundColor: theme.amberSoft }]}>
              <Ionicons name="megaphone-outline" size={18} color={theme.amber} />
            </View>
            <View style={s.grow}>
              <H>{a.title}</H>
              <Text style={[st.dateText, { color: theme.muted }]}>
                {`${istDate(a.created_at)} · ${istTime(a.created_at)}`}
              </Text>
            </View>
          </View>
          <Line>{a.body}</Line>
          <Button
            compact
            kind="soft"
            icon="checkmark-done-outline"
            label="home.markRead"
            onPress={() => read.mutate(a.id)}
          />
        </Card>
      ))}
    </Page>
  );
}

const st = StyleSheet.create({
  childHeader: { minHeight: 48 },
  classText: { fontSize: 13, ...bold("400"), marginTop: 1 },
  tripRow: {
    gap: 8,
    paddingTop: 12,
    marginTop: 4,
    borderTopWidth: 1,
  },
  tripHeader: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 8,
    flexWrap: "wrap",
  },
  dirTag: { flexDirection: "row", alignItems: "center", gap: 5 },
  dirText: { fontSize: 13, ...bold("600") },
  routeTitle: { fontSize: 16, ...bold("700") },
  metaRow: { flexDirection: "row", alignItems: "center", gap: 6 },
  metaText: { fontSize: 14, flexShrink: 1 },
  cardFoot: { paddingTop: 10, marginTop: 2, borderTopWidth: 1 },
  iconCircle: {
    width: 34,
    height: 34,
    borderRadius: 10,
    alignItems: "center",
    justifyContent: "center",
  },
  dateText: { fontSize: 12, marginTop: 2 },
});
