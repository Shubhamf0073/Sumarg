import Ionicons from "@expo/vector-icons/Ionicons";
import * as Location from "expo-location";
import { useEffect, useRef, useState } from "react";
import { AppState, Modal, StyleSheet, View } from "react-native";
import { useToday } from "../api/crew";
import { t } from "../i18n";
import { Button, H, Line, s } from "../ui/kit";
import { useTheme } from "../ui/theme";
import {
  handleCrewLocationUpdate,
  LOCATION_DISTANCE_INTERVAL_M,
  LOCATION_TIME_INTERVAL_MS,
  requestCrewLocationPermissions,
  startCrewTripLocation,
  stopCrewTripLocation,
} from "./tripLocation";

/**
 * Mounted only inside app/(driver)/_layout.tsx (never for parents or school staff): keeps background GPS updates
 * running strictly while the crew member has a `started` trip, shows the Play/App Store Prominent Disclosure before
 * requesting Always location permission, and falls back to foreground-only updates (never blocking trip start or
 * manual marks) if the crew member declines background permission.
 */
const TODAY_ACTIVE_POLL_MS = 30_000;

export function CrewTripLocationSync() {
  const theme = useTheme();
  const q = useToday();
  const runningTripId = (q.data?.trips ?? []).find((tr) => tr.status === "started")?.id ?? null;

  const [showDisclosure, setShowDisclosure] = useState(false);
  const [requesting, setRequesting] = useState(false);
  const [fgWatchTripId, setFgWatchTripId] = useState<number | null>(null);
  const [appActive, setAppActive] = useState(() => AppState.currentState === "active");
  const promptedRef = useRef(false);
  const refetchRef = useRef(q.refetch);
  refetchRef.current = q.refetch;

  // Refresh /api/crew/today on returning to foreground and gently every 30 s while active, so M8R.26 auto-starts,
  // M8R.16 admin starts/ends, and attendant phones engage and tear down background tracking automatically.
  useEffect(() => {
    const sub = AppState.addEventListener("change", (next) => {
      const active = next === "active";
      setAppActive(active);
      if (active) void refetchRef.current();
    });
    return () => sub.remove();
  }, []);

  useEffect(() => {
    if (!appActive) return;
    const timer = setInterval(() => {
      void refetchRef.current();
    }, TODAY_ACTIVE_POLL_MS);
    return () => clearInterval(timer);
  }, [appActive]);

  // Sync OS background task whenever the crew member's running trip starts or stops.
  useEffect(() => {
    if (!q.data) return;
    if (runningTripId === null) {
      setShowDisclosure(false);
      setFgWatchTripId(null);
      void stopCrewTripLocation();
      return;
    }

    let cancelled = false;
    void (async () => {
      try {
        const fg = await Location.getForegroundPermissionsAsync();
        const bg = fg.granted ? await Location.getBackgroundPermissionsAsync() : { granted: false };
        if (cancelled) return;

        if (fg.granted && bg.granted) {
          setFgWatchTripId(null);
          await startCrewTripLocation(runningTripId);
          return;
        }
        if (!promptedRef.current) {
          promptedRef.current = true;
          setShowDisclosure(true);
          return;
        }
        if (fg.granted) {
          await startCrewTripLocation(runningTripId);
          if (!cancelled) setFgWatchTripId(runningTripId);
        }
      } catch {
        // Location unavailable on device: trip continues normally.
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [q.data, runningTripId]);

  // Foreground-only fallback when crew granted "While using the app" instead of "Always".
  useEffect(() => {
    if (fgWatchTripId === null) return;
    let cancelled = false;
    let sub: Location.LocationSubscription | null = null;
    void (async () => {
      try {
        const sSub = await Location.watchPositionAsync(
          {
            accuracy: Location.Accuracy.High,
            timeInterval: LOCATION_TIME_INTERVAL_MS,
            distanceInterval: LOCATION_DISTANCE_INTERVAL_M,
          },
          (loc) => {
            void handleCrewLocationUpdate([loc]);
          },
        );
        if (cancelled) {
          sSub.remove();
        } else {
          sub = sSub;
        }
      } catch {
        // ignore foreground watcher failure
      }
    })();
    return () => {
      cancelled = true;
      sub?.remove();
    };
  }, [fgWatchTripId]);

  const onAcceptDisclosure = async () => {
    if (requesting || runningTripId === null) return;
    setRequesting(true);
    try {
      const mode = await requestCrewLocationPermissions();
      if (mode === "background") {
        setFgWatchTripId(null);
        await startCrewTripLocation(runningTripId);
      } else if (mode === "foreground") {
        await startCrewTripLocation(runningTripId);
        setFgWatchTripId(runningTripId);
      }
    } catch {
      // Never block the trip if permission dialog fails.
    } finally {
      setRequesting(false);
      setShowDisclosure(false);
    }
  };

  return (
    <Modal
      visible={showDisclosure}
      transparent
      animationType="fade"
      onRequestClose={() => setShowDisclosure(false)}
    >
      <View style={[st.shade, { backgroundColor: theme.overlay }]}>
        <View
          style={[s.card, st.sheet, { backgroundColor: theme.surface, borderColor: theme.border }]}
        >
          <View style={s.row}>
            <Ionicons name="navigate-circle-outline" size={24} color={theme.primaryInk} />
            <View style={s.grow}>
              <H>{t("crew.loc.title")}</H>
            </View>
          </View>
          <Line>{t("crew.loc.body")}</Line>
          <View style={st.bullets}>
            <View style={st.bulletRow}>
              <Ionicons name="checkmark-circle-outline" size={16} color={theme.green} />
              <View style={s.grow}>
                <Line tone="sub">{t("crew.loc.bulletActive")}</Line>
              </View>
            </View>
            <View style={st.bulletRow}>
              <Ionicons name="shield-checkmark-outline" size={16} color={theme.green} />
              <View style={s.grow}>
                <Line tone="sub">{t("crew.loc.bulletPrivate")}</Line>
              </View>
            </View>
          </View>
          <Button
            icon="location-outline"
            label="crew.loc.allow"
            busy={requesting}
            onPress={() => void onAcceptDisclosure()}
          />
          <Button
            kind="soft"
            label="crew.loc.notNow"
            disabled={requesting}
            onPress={() => setShowDisclosure(false)}
          />
        </View>
      </View>
    </Modal>
  );
}

const st = StyleSheet.create({
  shade: { flex: 1, justifyContent: "center", padding: 16 },
  sheet: { gap: 12 },
  bullets: { gap: 8 },
  bulletRow: { flexDirection: "row", alignItems: "flex-start", gap: 8 },
});
