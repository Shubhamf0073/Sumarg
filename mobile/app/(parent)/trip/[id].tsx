import Ionicons from "@expo/vector-icons/Ionicons";
import { useLocalSearchParams } from "expo-router";
import { StyleSheet, View } from "react-native";
import { useTrip } from "../../../src/api/parent";
import { useFeatures, useInstitutionKind } from "../../../src/features";
import { t, tk } from "../../../src/i18n";
import { istTime } from "../../../src/parent/format";
import { bold } from "../../../src/ui/font";
import { Card, H, Line, Page, PhotoLink, Section, StatusPill, s } from "../../../src/ui/kit";
import { Text } from "../../../src/ui/text";
import { type Tone, useTheme } from "../../../src/ui/theme";

const STATUS_TONE: Record<string, Tone> = {
  scheduled: "neutral",
  started: "green",
  completed: "blue",
  cancelled: "red",
};

/** A trip's timeline: every stop planned vs actual, and my children's board/alight events at their stops. */
export default function TripScreen() {
  const theme = useTheme();
  const id = Number(useLocalSearchParams<{ id: string }>().id) || 0;
  const q = useTrip(id);
  const features = useFeatures();
  const kind = useInstitutionKind();
  const trip = q.data;
  const stops = trip?.stops ?? [];

  return (
    <Page q={q} hasData={Boolean(trip)}>
      {trip ? (
        <>
          <Card accent={STATUS_TONE[trip.status] ?? "neutral"}>
            <View style={s.row}>
              <View style={s.grow}>
                <H>
                  {trip.route.code} {trip.route.name}
                </H>
              </View>
              <StatusPill
                label={t(`tripStatus.${trip.status}`)}
                tone={STATUS_TONE[trip.status] ?? "neutral"}
              />
            </View>
            <Line tone="sub">
              {trip.service_date} ·{" "}
              {tk(trip.route.direction === "to_school" ? "dir.to_school" : "dir.from_school", kind)}{" "}
              · {trip.bus.label} {trip.bus.reg_no}
            </Line>
            {trip.started_at ? (
              <View style={s.row}>
                <Ionicons name="time-outline" size={15} color={theme.muted} />
                <Line tone="sub">
                  {istTime(trip.started_at)}
                  {trip.ended_at ? ` – ${istTime(trip.ended_at)}` : ""}
                </Line>
              </View>
            ) : null}
          </Card>

          {stops.length ? <Section title="tripView.stops" /> : null}
          {stops.length ? (
            <Card>
              {stops.map((stItem, idx) => {
                const events = (trip.children ?? []).flatMap((c) =>
                  (c.events ?? [])
                    .filter((e) => e.stop_id === stItem.id)
                    .map((e) => ({ ...e, child: c.name })),
                );
                const mine = (trip.children ?? []).some((c) => c.stop_id === stItem.id);
                const actual = stItem.arrived_at ?? stItem.departed_at;
                const isLast = idx === stops.length - 1;
                const dotColor = stItem.skipped
                  ? theme.amber
                  : actual
                    ? theme.green
                    : mine
                      ? theme.primary
                      : theme.border;
                return (
                  <View key={stItem.id} style={styles.stopRow}>
                    <View style={styles.rail}>
                      <View
                        style={[
                          styles.dot,
                          {
                            backgroundColor: dotColor,
                            borderColor: mine ? theme.primarySoft : theme.surface,
                          },
                        ]}
                      />
                      {!isLast ? (
                        <View
                          style={[
                            styles.connector,
                            { backgroundColor: actual ? theme.green : theme.border },
                          ]}
                        />
                      ) : null}
                    </View>
                    <View
                      style={[
                        styles.stopBody,
                        mine && {
                          backgroundColor: theme.primarySoft,
                          borderColor: theme.primary,
                          borderWidth: 1,
                          borderRadius: 12,
                          padding: 10,
                          marginBottom: 8,
                        },
                      ]}
                    >
                      <View style={s.row}>
                        <Text
                          style={[
                            s.grow,
                            {
                              fontSize: 15,
                              color: theme.ink,
                              ...bold(mine ? "700" : "400"),
                            },
                          ]}
                        >
                          {stItem.seq}. {stItem.name}
                        </Text>
                        <Text style={[s.time, { color: theme.sub }]}>
                          {istTime(stItem.planned_at)}
                        </Text>
                      </View>
                      {stItem.skipped ? (
                        <Line tone="amber">{t("tripView.skipped")}</Line>
                      ) : actual ? (
                        <Line tone="green">
                          {t("tripView.reached")} {istTime(actual)}
                        </Line>
                      ) : null}
                      {events.map((e) => (
                        <View key={e.boarding_id} style={{ marginTop: 4 }}>
                          <Line tone={e.kind === "board" ? "green" : "blue"}>
                            {e.child} · {t(e.kind === "board" ? "event.board" : "event.alight")}{" "}
                            {istTime(e.at)}
                            {e.method === "manual" ? ` · ${t("event.manual")}` : ""}
                          </Line>
                          {features.boarding_photos && e.has_photo ? (
                            <PhotoLink boardingId={e.boarding_id} />
                          ) : null}
                        </View>
                      ))}
                    </View>
                  </View>
                );
              })}
            </Card>
          ) : null}

          {(trip.children ?? []).some((c) => (c.events ?? []).some((e) => e.stop_id === null)) ? (
            <>
              {/* Rev R has no position until M8R.2, so every event lands here: not "away from stops". */}
              <Section
                title={features.live_location ? "tripView.awayFromStops" : "tripView.events"}
              />
              {(trip.children ?? []).flatMap((c) =>
                (c.events ?? [])
                  .filter((e) => e.stop_id === null)
                  .map((e) => (
                    <Card key={e.boarding_id} accent={e.kind === "board" ? "green" : "blue"}>
                      <Line tone={e.kind === "board" ? "green" : "blue"}>
                        {c.name} · {t(e.kind === "board" ? "event.board" : "event.alight")}{" "}
                        {istTime(e.at)}
                      </Line>
                      {features.boarding_photos && e.has_photo ? (
                        <PhotoLink boardingId={e.boarding_id} />
                      ) : null}
                    </Card>
                  )),
              )}
            </>
          ) : null}
        </>
      ) : null}
    </Page>
  );
}

const styles = StyleSheet.create({
  stopRow: { flexDirection: "row", gap: 12 },
  rail: { width: 18, alignItems: "center" },
  dot: {
    width: 14,
    height: 14,
    borderRadius: 7,
    borderWidth: 2,
    marginTop: 4,
  },
  connector: { width: 2, flex: 1, marginVertical: 2 },
  stopBody: { flex: 1, paddingBottom: 14, gap: 4 },
});
