import { useLocalSearchParams } from "expo-router";
import { View } from "react-native";
import { useTrip } from "../../../src/api/parent";
import { useFeatures } from "../../../src/features";
import { t } from "../../../src/i18n";
import { istTime } from "../../../src/parent/format";
import { bold } from "../../../src/ui/font";
import { Card, H, Line, Page, PhotoLink, Section, s } from "../../../src/ui/kit";
import { Text } from "../../../src/ui/text";

/** A trip's timeline: every stop planned vs actual, and my children's board/alight events at their stops. */
export default function TripScreen() {
  const id = Number(useLocalSearchParams<{ id: string }>().id) || 0;
  const q = useTrip(id);
  const features = useFeatures();
  const trip = q.data;

  return (
    <Page q={q} hasData={Boolean(trip)}>
      {trip ? (
        <>
          <Card>
            <H>
              {trip.route.code} {trip.route.name}
            </H>
            <Line tone="sub">
              {trip.service_date} ·{" "}
              {t(trip.route.direction === "to_school" ? "dir.to_school" : "dir.from_school")} ·{" "}
              {trip.bus.label} {trip.bus.reg_no}
            </Line>
            <Line>
              {t(`tripStatus.${trip.status}`)}
              {trip.started_at ? ` · ${istTime(trip.started_at)}` : ""}
              {trip.ended_at ? ` – ${istTime(trip.ended_at)}` : ""}
            </Line>
          </Card>

          <Section title="tripView.stops" />
          {(trip.stops ?? []).map((st) => {
            const events = (trip.children ?? []).flatMap((c) =>
              (c.events ?? [])
                .filter((e) => e.stop_id === st.id)
                .map((e) => ({ ...e, child: c.name })),
            );
            const mine = (trip.children ?? []).some((c) => c.stop_id === st.id);
            const actual = st.arrived_at ?? st.departed_at;
            return (
              <Card key={st.id}>
                <View style={s.row}>
                  <Text
                    style={[
                      s.grow,
                      { fontSize: 15, color: "#0f172a", ...bold(mine ? "700" : "400") },
                    ]}
                  >
                    {st.seq}. {st.name}
                  </Text>
                  <Text style={[s.time, { color: "#475569" }]}>{istTime(st.planned_at)}</Text>
                </View>
                {st.skipped ? (
                  <Line tone="amber">{t("tripView.skipped")}</Line>
                ) : actual ? (
                  <Line tone="green">
                    {t("tripView.reached")} {istTime(actual)}
                  </Line>
                ) : null}
                {events.map((e) => (
                  <View key={e.boarding_id}>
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
              </Card>
            );
          })}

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
                    <Card key={e.boarding_id}>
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
