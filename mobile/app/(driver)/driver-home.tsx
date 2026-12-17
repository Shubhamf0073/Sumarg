import { router } from "expo-router";
import { View } from "react-native";
import { type CrewTrip, useToday } from "../../src/api/crew";
import { pickTrip, tally } from "../../src/driver/logic";
import { SosButton } from "../../src/driver/SosButton";
import { t, tf } from "../../src/i18n";
import { Card, Empty, H, Line, Page, s } from "../../src/ui/kit";

const TONE = { scheduled: "sub", started: "green", completed: "blue", cancelled: "red" } as const;

/** Driver/attendant home: SOS, then my trips today (or still running); a trip opens on the Trip tab. */
export default function DriverHome() {
  const q = useToday();
  const trips = q.data?.trips ?? [];
  const current = pickTrip(trips);
  return (
    <Page q={q} hasData={!!q.data}>
      <Card>
        <SosButton tripId={current?.status === "started" ? current.id : undefined} />
      </Card>
      {trips.length === 0 ? <Empty text="crew.noTrips" /> : null}
      {trips.map((tr) => (
        <TripCard key={tr.id} trip={tr} />
      ))}
    </Page>
  );
}

function TripCard({ trip }: { trip: CrewTrip }) {
  const n = tally(trip);
  return (
    <Card onPress={() => router.navigate({ pathname: "/trip", params: { id: String(trip.id) } })}>
      <View style={s.row}>
        <View style={s.grow}>
          <H>
            {trip.route.code} · {trip.route.name}
          </H>
        </View>
        <Line tone={TONE[trip.status]}>{t(`crew.status.${trip.status}`)}</Line>
      </View>
      <Line tone="sub">
        {trip.bus} · {t(`dir.${trip.route.direction}`)} ·{" "}
        {tf("crew.starts", { time: trip.planned_start })}
      </Line>
      <Line tone="sub">{t(`crew.role.${trip.role}`)}</Line>
      {trip.status !== "cancelled" ? <Line>{tf("crew.tally", n)}</Line> : null}
      {trip.cancel_reason ? <Line tone="red">{trip.cancel_reason}</Line> : null}
    </Card>
  );
}
