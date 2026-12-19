import { router } from "expo-router";
import { View } from "react-native";
import { type TodayTrip, useHome, useMarkRead, useSetLanguage } from "../../src/api/parent";
import { LIVE_LOCATION_ENABLED } from "../../src/features";
import { LANG_NAMES, t, tf } from "../../src/i18n";
import { istDate, istTime, plannedAt, tripStateKey } from "../../src/parent/format";
import { useLangSuggestion } from "../../src/parent/langPrompt";
import { Button, Card, Empty, H, Line, Page, Section, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

const TONE = {
  "trip.absent": "amber",
  "trip.onBoard": "green",
  "trip.alighted": "green",
  "trip.running": "blue",
  "trip.cancelled": "red",
} as const;

function TripRow({ trip }: { trip: TodayTrip }) {
  const key = tripStateKey(trip);
  const live = LIVE_LOCATION_ENABLED && trip.status === "started" && !trip.absent;
  const times = [
    trip.boarded_at ? tf("trip.boardedAt", { time: istTime(trip.boarded_at) }) : null,
    trip.alighted_at ? tf("trip.alightedAt", { time: istTime(trip.alighted_at) }) : null,
  ].filter(Boolean);
  return (
    <View style={{ gap: 4, paddingTop: 8, borderTopWidth: 1, borderTopColor: "#e2e8f0" }}>
      <Text style={{ fontSize: 13, color: "#475569" }}>
        {t(trip.direction === "to_school" ? "dir.to_school" : "dir.from_school")} ·{" "}
        {trip.route.code} ·{" "}
        {/* The child's stop and its time, as on the child card; no stop set → the route's start. */}
        {trip.stop
          ? `${trip.stop.name} · ${plannedAt(trip.planned_start, trip.stop.planned_offset_s)}`
          : trip.planned_start}
      </Text>
      <Line tone={key in TONE ? TONE[key as keyof typeof TONE] : undefined}>{t(key)}</Line>
      {times.length ? <Line>{times.join(" · ")}</Line> : null}
      {live ? (
        <Button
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
          kind="soft"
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
  const q = useHome();
  const read = useMarkRead();
  const setLang = useSetLanguage();
  const home = q.data;
  const { offer, done } = useLangSuggestion(home?.language);
  const children = home?.children ?? [];
  const announcements = home?.announcements ?? [];

  return (
    <Page q={q} hasData={Boolean(home)}>
      {offer && home ? (
        <Card>
          <Line>{tf("home.langOffer", { lang: LANG_NAMES[offer] })}</Line>
          <Button
            label="home.langUse"
            busy={setLang.isPending}
            onPress={() => setLang.mutate(offer, { onSuccess: done })}
          />
          <Button kind="soft" label="home.langKeep" onPress={done} />
        </Card>
      ) : null}
      {children.length === 0 ? <Empty text="home.noChildren" /> : null}
      {children.map((c) => (
        <Card key={c.id}>
          <View style={s.row}>
            <View style={s.grow}>
              <H>{c.name}</H>
              <Text style={{ color: "#475569" }}>
                {c.class_name} {c.section}
              </Text>
            </View>
          </View>
          {(c.trips ?? []).length === 0 ? <Line tone="sub">{t("home.noRoute")}</Line> : null}
          {(c.trips ?? []).map((trip) => (
            <TripRow key={trip.direction} trip={trip} />
          ))}
          <Button
            kind="soft"
            label="home.markAbsent"
            onPress={() =>
              router.push({ pathname: "/(parent)/absence", params: { student_id: String(c.id) } })
            }
          />
        </Card>
      ))}

      {announcements.length ? <Section title="home.announcements" /> : null}
      {announcements.map((a) => (
        <Card key={a.id}>
          <H>{a.title}</H>
          <Text style={{ color: "#475569", fontSize: 13 }}>
            {istDate(a.created_at)} {istTime(a.created_at)}
          </Text>
          <Line>{a.body}</Line>
          <Button kind="soft" label="home.markRead" onPress={() => read.mutate(a.id)} />
        </Card>
      ))}
    </Page>
  );
}
