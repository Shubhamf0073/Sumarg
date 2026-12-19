import { Redirect, router, useLocalSearchParams } from "expo-router";
import { useMemo } from "react";
import { StyleSheet, View } from "react-native";
import MapView, { Marker, Polyline, PROVIDER_GOOGLE } from "react-native-maps";
import { ApiError, useHome, useLive, useTrip } from "../../src/api/parent";
import { useFeatures } from "../../src/features";
import { t, tf } from "../../src/i18n";
import { decodePolyline, istTime, minutesUntil } from "../../src/parent/format";
import { useScreenActive } from "../../src/parent/useScreenActive";
import { Button, Card, Chips, Empty, ErrorBanner, H, Line, Page, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

/** Routes running now for my children, one entry per route (siblings on one bus share it). */
function useRunningRoutes() {
  const home = useHome();
  const routes = useMemo(() => {
    const seen = new Map<
      number,
      { routeId: number; tripId: number | null; label: string; stopIds: number[] }
    >();
    for (const c of home.data?.children ?? []) {
      for (const trip of c.trips ?? []) {
        if (trip.status !== "started") continue;
        const r = seen.get(trip.route.id) ?? {
          routeId: trip.route.id,
          tripId: trip.trip_id,
          label: `${trip.route.code} · ${t(trip.direction === "to_school" ? "dir.to_school" : "dir.from_school")}`,
          stopIds: [],
        };
        if (trip.stop) r.stopIds.push(trip.stop.id);
        seen.set(trip.route.id, r);
      }
    }
    return [...seen.values()];
  }, [home.data]);
  return { home, routes };
}

export default function Tracking() {
  // Live location off for this school (M8R.11): no map, whatever routed here — the tab and push links are hidden too.
  return useFeatures().live_location ? <TrackingOn /> : <Redirect href="/(parent)/parent-home" />;
}

function TrackingOn() {
  const params = useLocalSearchParams<{ route_id?: string; trip_id?: string }>();
  const active = useScreenActive();
  const { home, routes } = useRunningRoutes();

  const wanted =
    routes.find((r) => String(r.routeId) === params.route_id) ??
    routes.find((r) => r.tripId !== null && String(r.tripId) === params.trip_id) ??
    routes[0] ??
    null;
  // A route asked for by a link but not running now still gets one call: the server answers no_trip.
  const routeId = wanted?.routeId ?? (params.route_id ? Number(params.route_id) || null : null);

  const live = useLive(routeId, active);
  const trip = useTrip(live.data?.trip_id ?? 0);

  const line = useMemo(
    () => (trip.data?.polyline ? decodePolyline(trip.data.polyline) : []),
    [trip.data?.polyline],
  );
  const myStops = (trip.data?.stops ?? []).filter((st) => wanted?.stopIds.includes(st.id));
  const pos = live.data?.position;
  const centre = pos ?? myStops[0] ?? trip.data?.stops?.[0];
  const noTrip = live.error instanceof ApiError && live.error.code === "no_trip";
  const eta = minutesUntil(live.data?.eta_my_stop, Date.now());

  if (!routeId) {
    return (
      <Page q={home} hasData={Boolean(home.data)}>
        <Empty text="live.noneRunning" />
      </Page>
    );
  }

  return (
    <View style={{ flex: 1, backgroundColor: "#f1f5f9" }}>
      {routes.length > 1 ? (
        <View style={{ padding: 12 }}>
          <Chips
            options={routes.map((r) => ({ value: String(r.routeId), label: r.label }))}
            value={String(routeId)}
            onChange={(v) => router.setParams({ route_id: v, trip_id: "" })}
          />
        </View>
      ) : null}

      {noTrip ? (
        <View style={{ padding: 16 }}>
          <Empty text="live.noTrip" />
        </View>
      ) : (
        <>
          {centre ? (
            <MapView
              provider={PROVIDER_GOOGLE}
              style={styles.map}
              initialRegion={{
                latitude: centre.lat,
                longitude: centre.lon,
                latitudeDelta: 0.03,
                longitudeDelta: 0.03,
              }}
            >
              {line.length > 1 ? (
                <Polyline coordinates={line} strokeColor="#1d4ed8" strokeWidth={4} />
              ) : null}
              {myStops.map((st) => (
                <Marker
                  key={st.id}
                  coordinate={{ latitude: st.lat, longitude: st.lon }}
                  title={st.name}
                  pinColor="green"
                />
              ))}
              {pos ? (
                <Marker
                  coordinate={{ latitude: pos.lat, longitude: pos.lon }}
                  title={live.data?.bus.label}
                  pinColor="blue"
                  rotation={pos.heading ?? 0}
                />
              ) : null}
            </MapView>
          ) : (
            <View style={[styles.map, styles.mapEmpty]}>
              <Text style={{ color: "#475569" }}>{t("live.noFix")}</Text>
            </View>
          )}

          <View style={{ padding: 16, gap: 12 }}>
            {live.isError && !noTrip ? (
              <ErrorBanner error={live.error} cached={Boolean(live.data)} />
            ) : null}
            {live.data ? (
              <Card>
                <View style={s.row}>
                  <H>{live.data.bus.label}</H>
                  <Text style={{ color: "#475569" }}>{live.data.bus.reg_no}</Text>
                </View>
                {!live.data.online ? <Line tone="amber">{t("live.offline")}</Line> : null}
                <Line>
                  {eta === null
                    ? t("live.etaNone")
                    : eta === 0
                      ? t("live.etaNow")
                      : tf("live.eta", { min: eta, time: istTime(live.data.eta_my_stop) })}
                </Line>
                {live.data.next_stop ? (
                  <Line tone="sub">{tf("live.nextStop", { stop: live.data.next_stop.name })}</Line>
                ) : null}
                {pos ? (
                  <Line tone="sub">{tf("live.updated", { time: istTime(pos.at) })}</Line>
                ) : null}
                <Button
                  kind="soft"
                  label="home.viewTrip"
                  onPress={() =>
                    router.push({
                      pathname: "/(parent)/trip/[id]",
                      params: { id: String(live.data?.trip_id) },
                    })
                  }
                />
              </Card>
            ) : null}
          </View>
        </>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  map: { height: 320, width: "100%" },
  mapEmpty: { alignItems: "center", justifyContent: "center", backgroundColor: "#e2e8f0" },
});
