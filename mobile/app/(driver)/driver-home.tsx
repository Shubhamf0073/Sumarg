import Ionicons from "@expo/vector-icons/Ionicons";
import { router } from "expo-router";
import { View } from "react-native";
import { type CrewTrip, useToday } from "../../src/api/crew";
import { pickTrip, tally } from "../../src/driver/logic";
import { SosButton } from "../../src/driver/SosButton";
import { useInstitutionKind } from "../../src/features";
import { t, tf, tk } from "../../src/i18n";
import { Card, Empty, H, Line, Page, StatBar, StatusPill, s } from "../../src/ui/kit";
import { type Tone, useTheme } from "../../src/ui/theme";

const TONE: Record<CrewTrip["status"], Tone> = {
  scheduled: "neutral",
  started: "green",
  completed: "blue",
  cancelled: "red",
};

/** Driver/attendant home: SOS, then my trips today (or still running); a trip opens on the Trip tab. */
export default function DriverHome() {
  const q = useToday();
  const trips = q.data?.trips ?? [];
  const current = pickTrip(trips);
  return (
    <Page q={q} hasData={!!q.data}>
      <SosButton tripId={current?.status === "started" ? current.id : undefined} />
      {trips.length === 0 ? <Empty text="crew.noTrips" icon="bus-outline" /> : null}
      {trips.map((tr) => (
        <TripCard key={tr.id} trip={tr} />
      ))}
    </Page>
  );
}

function TripCard({ trip }: { trip: CrewTrip }) {
  const theme = useTheme();
  const kind = useInstitutionKind();
  const n = tally(trip);
  const running = trip.status === "started";
  return (
    <Card
      accent={running ? "green" : TONE[trip.status]}
      onPress={() => router.navigate({ pathname: "/trip", params: { id: String(trip.id) } })}
    >
      <View style={s.row}>
        <View style={s.grow}>
          <H>
            {trip.route.code} · {trip.route.name}
          </H>
        </View>
        <StatusPill
          label={t(`crew.status.${trip.status}`)}
          tone={TONE[trip.status]}
          pulse={running}
        />
        <Ionicons name="chevron-forward" size={18} color={theme.muted} />
      </View>
      <Line tone="sub">
        {trip.bus} · {tk(`dir.${trip.route.direction}`, kind)} ·{" "}
        {tf("crew.starts", { time: trip.planned_start })}
      </Line>
      <Line tone="sub">{t(`crew.role.${trip.role}`)}</Line>
      {trip.status !== "cancelled" ? (
        <StatBar
          items={[
            { label: t("crew.place.on"), value: n.on, tone: "green" },
            { label: t("crew.place.off"), value: n.off, tone: "blue" },
            { label: t("crew.place.waiting"), value: n.waiting, tone: "sub" },
            { label: t("crew.place.absent"), value: n.absent, tone: "amber" },
          ]}
        />
      ) : null}
      {trip.cancel_reason ? <Line tone="red">{trip.cancel_reason}</Line> : null}
    </Card>
  );
}
