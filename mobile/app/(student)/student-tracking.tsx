import Ionicons from "@expo/vector-icons/Ionicons";
import { Redirect, router, useLocalSearchParams } from "expo-router";
import { useMemo } from "react";
import { RefreshControl, ScrollView, StyleSheet, View } from "react-native";
import { ApiError } from "../../src/api/parent";
import { useStudentHome, useStudentLive, useStudentTrip } from "../../src/api/student";
import { useFeatures, useInstitutionKind } from "../../src/features";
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
import { type OsmMobilePin, OsmMapView } from "../../src/ui/osm-map";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

export default function StudentTrackingScreen() {
  return useFeatures().live_location ? (
    <StudentTrackingOn />
  ) : (
    <Redirect href="/(student)/student-home" />
  );
}

function StudentTrackingOn() {
  const theme = useTheme();
  const kind = useInstitutionKind();
  const params = useLocalSearchParams<{ route_id?: string }>();
  const active = useScreenActive();
  const home = useStudentHome(active);

  const running = useMemo(
    () =>
      (home.data?.trips ?? [])
        .filter((tr) => tr.status === "started")
        .map((tr) => ({
          routeId: tr.route.id,
          tripId: tr.trip_id ?? 0,
          stopId: tr.stop?.id ?? null,
          label: `${tr.route.code} · ${tk(tr.direction === "to_school" ? "dir.to_school" : "dir.from_school", kind)}`,
        })),
    [home.data?.trips, kind],
  );

  const wanted =
    running.find((r) => String(r.routeId) === params.route_id) ?? running[0] ?? null;
  const routeId = wanted?.routeId ?? (params.route_id ? Number(params.route_id) || null : null);

  const live = useStudentLive(routeId, active);
  const trip = useStudentTrip(live.data?.trip_id ?? wanted?.tripId ?? 0);

  const line = useMemo(
    () => (trip.data?.polyline ? decodePolyline(trip.data.polyline) : []),
    [trip.data?.polyline],
  );
  const myStops = (trip.data?.stops ?? []).filter(
    (st) => wanted?.stopId != null && st.id === wanted.stopId && st.lat != null && st.lon != null,
  );
  const firstStop = (trip.data?.stops ?? []).find((st) => st.lat != null && st.lon != null);
  const pos = live.data?.position;
  const centre =
    pos ??
    (myStops[0] && myStops[0].lat != null && myStops[0].lon != null
      ? { lat: myStops[0].lat, lon: myStops[0].lon }
      : firstStop && firstStop.lat != null && firstStop.lon != null
        ? { lat: firstStop.lat, lon: firstStop.lon }
        : null);
  const noTrip =
    live.error instanceof ApiError &&
    (live.error.code === "no_trip" || live.error.code === "not_found");
  const eta = minutesUntil(live.data?.eta_my_stop, Date.now());

  if (!routeId) {
    return (
      <Page q={home} hasData={Boolean(home.data)}>
        <Empty text={instKey("live.noneRunning", kind)} icon="map-outline" />
      </Page>
    );
  }

  const pins: OsmMobilePin[] = [
    ...myStops.map((st) => ({
      id: `stop-${st.id}`,
      latitude: st.lat ?? 0,
      longitude: st.lon ?? 0,
      label: st.name,
      tone: "stop" as const,
    })),
    ...(pos
      ? [
          {
            id: "bus",
            latitude: pos.lat,
            longitude: pos.lon,
            label: live.data?.bus.label,
            tone: "bus" as const,
            heading: pos.heading,
          },
        ]
      : []),
  ];

  return (
    <View style={{ flex: 1, backgroundColor: theme.bg }}>
      {running.length > 1 ? (
        <View
          style={[
            styles.chipBar,
            { backgroundColor: theme.surface, borderBottomColor: theme.border },
          ]}
        >
          <Chips
            options={running.map((r) => ({ value: String(r.routeId), label: r.label }))}
            value={String(routeId)}
            onChange={(v) => router.setParams({ route_id: v })}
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
              <OsmMapView
                center={{ latitude: centre.lat, longitude: centre.lon }}
                polyline={line}
                pins={pins}
              />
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
                  kind="outline"
                  icon="arrow-back-outline"
                  label="tab.home"
                  onPress={() => router.replace("/(student)/student-home")}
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
