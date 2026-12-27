import Ionicons from "@expo/vector-icons/Ionicons";
import { Redirect, router, useLocalSearchParams } from "expo-router";
import { useMemo } from "react";
import { RefreshControl, ScrollView, StyleSheet, View } from "react-native";
import MapView, { Marker, Polyline, PROVIDER_GOOGLE } from "react-native-maps";
import { ApiError, useHome, useLive, useTrip } from "../../src/api/parent";
import { type InstitutionKind, useFeatures, useInstitutionKind } from "../../src/features";
import { instKey, t, tf, tk } from "../../src/i18n";
import { decodePolyline, istTime, minutesUntil } from "../../src/parent/format";
import { useScreenActive } from "../../src/parent/useScreenActive";
import {
  Button,
  Card,
  Chips,
  Empty,
  ErrorBanner,
  H,
  Line,
  Page,
  StatusPill,
  s,
} from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** Routes running now for my children, one entry per route (siblings on one bus share it). */
function useRunningRoutes(kind: InstitutionKind) {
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
          label: `${trip.route.code} · ${tk(trip.direction === "to_school" ? "dir.to_school" : "dir.from_school", kind)}`,
          stopIds: [],
        };
        if (trip.stop) r.stopIds.push(trip.stop.id);
        seen.set(trip.route.id, r);
      }
    }
    return [...seen.values()];
  }, [home.data, kind]);
  return { home, routes };
}

export default function Tracking() {
  // Live location off for this school (M8R.11): no map, whatever routed here — the tab and push links are hidden too.
  return useFeatures().live_location ? <TrackingOn /> : <Redirect href="/(parent)/parent-home" />;
}

function TrackingOn() {
  const theme = useTheme();
  const kind = useInstitutionKind();
  const params = useLocalSearchParams<{ route_id?: string; trip_id?: string }>();
  const active = useScreenActive();
  const { home, routes } = useRunningRoutes(kind);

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
        <Empty text={instKey("live.noneRunning", kind)} icon="map-outline" />
      </Page>
    );
  }

  return (
    <View style={{ flex: 1, backgroundColor: theme.bg }}>
      {routes.length > 1 ? (
        <View
          style={[
            styles.chipBar,
            { backgroundColor: theme.surface, borderBottomColor: theme.border },
          ]}
        >
          <Chips
            options={routes.map((r) => ({ value: String(r.routeId), label: r.label }))}
            value={String(routeId)}
            onChange={(v) => router.setParams({ route_id: v, trip_id: "" })}
          />
        </View>
      ) : null}

      {noTrip ? (
        <View style={{ padding: 16 }}>
          <Empty text="live.noTrip" icon="bus-outline" />
        </View>
      ) : (
        <View style={styles.split}>
          {centre ? (
            <View style={[styles.mapWrap, { borderColor: theme.border }]}>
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
                  <Polyline coordinates={line} strokeColor={theme.primary} strokeWidth={4} />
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
            </View>
          ) : (
            <View
              style={[
                styles.mapEmpty,
                { backgroundColor: theme.surfaceSubtle, borderColor: theme.border },
              ]}
            >
              <Ionicons name="locate-outline" size={28} color={theme.muted} />
              <Text style={{ color: theme.sub }}>{t("live.noFix")}</Text>
            </View>
          )}

          <ScrollView
            style={styles.sheetScroll}
            contentContainerStyle={styles.sheet}
            refreshControl={
              <RefreshControl
                refreshing={live.isRefetching}
                onRefresh={() => void live.refetch()}
                tintColor={theme.primaryInk}
                colors={[theme.primaryInk]}
              />
            }
          >
            {live.isError && !noTrip ? (
              <ErrorBanner
                error={live.error}
                cached={Boolean(live.data)}
                onRetry={() => void live.refetch()}
              />
            ) : null}
            {live.data ? (
              <Card accent={live.data.online ? "green" : "amber"}>
                <View style={s.row}>
                  <View style={s.grow}>
                    <H>{live.data.bus.label}</H>
                    <Text style={{ color: theme.sub, fontSize: 13 }}>{live.data.bus.reg_no}</Text>
                  </View>
                  <StatusPill
                    label={
                      pos
                        ? tf("live.updated", { time: istTime(pos.at) })
                        : t(live.data.online ? "tripStatus.started" : "live.offline")
                    }
                    tone={live.data.online ? "green" : "amber"}
                    icon={live.data.online ? "radio-outline" : "warning-outline"}
                    pulse={live.data.online}
                  />
                </View>

                {!live.data.online ? <Line tone="amber">{t("live.offline")}</Line> : null}

                <View style={[styles.etaBox, { backgroundColor: theme.primarySoft }]}>
                  <Ionicons name="time-outline" size={18} color={theme.primaryInk} />
                  <View style={s.grow}>
                    <Line tone="primary">
                      {eta === null
                        ? t("live.etaNone")
                        : eta === 0
                          ? t("live.etaNow")
                          : tf("live.eta", { min: eta, time: istTime(live.data.eta_my_stop) })}
                    </Line>
                  </View>
                </View>

                {live.data.next_stop ? (
                  <View style={s.row}>
                    <Ionicons name="pin-outline" size={16} color={theme.muted} />
                    <Line tone="sub">
                      {tf("live.nextStop", { stop: live.data.next_stop.name })}
                    </Line>
                  </View>
                ) : null}

                <Button
                  kind="soft"
                  icon="git-commit-outline"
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
          </ScrollView>
        </View>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  chipBar: { padding: 12, borderBottomWidth: 1 },
  split: { flex: 1 },
  mapWrap: { flex: 1, minHeight: 260, borderBottomWidth: 1 },
  map: { flex: 1, width: "100%" },
  mapEmpty: {
    flex: 1,
    minHeight: 260,
    alignItems: "center",
    justifyContent: "center",
    gap: 8,
    borderBottomWidth: 1,
  },
  sheetScroll: { maxHeight: "48%", flexGrow: 0 },
  sheet: { padding: 16, gap: 12 },
  etaBox: {
    flexDirection: "row",
    alignItems: "center",
    gap: 8,
    padding: 12,
    borderRadius: 12,
  },
});
