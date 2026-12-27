import Ionicons from "@expo/vector-icons/Ionicons";
import type { ReactNode } from "react";
import { StyleSheet, View } from "react-native";
import { type InstitutionKind, useFeatures } from "../features";
import { type StringKey, t, tf, tk } from "../i18n";
import { istTime, plannedAt } from "../parent/format";
import { resolveStage, type RideStage } from "../student/format";
import { bold } from "./font";
import { StatusPill } from "./kit";
import { Text } from "./text";
import { type Tone, toneColors, useTheme } from "./theme";

export type RideLegData = {
  direction: "to_school" | "from_school";
  route: { id: number; code: string; name: string };
  stop?: { id: number; name?: string | null; planned_offset_s: number } | null;
  trip_id?: number | null;
  status: "scheduled" | "started" | "completed" | "cancelled" | "none";
  stage?: RideStage;
  planned_start: string;
  started_at?: string | null;
  ended_at?: string | null;
  boarded_at: string | null;
  alighted_at: string | null;
  absent: boolean;
  bus_label?: string | null;
  bus_reg_no?: string | null;
  driver_name?: string | null;
};

export function stagePresentation(stage: RideStage): {
  labelKey: StringKey;
  tone: Tone;
  accent: Tone;
  pulse: boolean;
} {
  switch (stage) {
    case "boarded":
      return { labelKey: "ride.stage.boarded", tone: "green", accent: "green", pulse: true };
    case "in_transit":
      return { labelKey: "ride.stage.in_transit", tone: "blue", accent: "blue", pulse: true };
    case "completed":
      return { labelKey: "ride.stage.completed", tone: "green", accent: "green", pulse: false };
    case "absent":
      return { labelKey: "ride.stage.absent", tone: "amber", accent: "amber", pulse: false };
    case "cancelled":
      return { labelKey: "ride.stage.cancelled", tone: "red", accent: "red", pulse: false };
    case "scheduled":
      return { labelKey: "ride.stage.scheduled", tone: "neutral", accent: "primary", pulse: false };
    default:
      return { labelKey: "ride.stage.none", tone: "neutral", accent: "neutral", pulse: false };
  }
}

/** 3-stat tabular-nums summary strip (crisp hairline dividers, safe down to 360 px width). */
export function RideStatStrip({
  items,
}: {
  items: readonly { label: string; value: string | number; tone?: Tone }[];
}) {
  const theme = useTheme();
  return (
    <View
      style={[
        st.statStrip,
        { backgroundColor: theme.surface, borderColor: theme.border, borderTopColor: theme.cardTopEdge },
      ]}
    >
      {items.map((item, idx) => {
        const fg = item.tone ? toneColors(theme, item.tone).fg : theme.ink;
        return (
          <View
            key={item.label}
            style={[
              st.statCell,
              idx > 0 && { borderLeftWidth: 1, borderLeftColor: theme.border },
            ]}
          >
            <Text numberOfLines={1} style={[st.statVal, { color: fg }]}>
              {String(item.value)}
            </Text>
            <Text numberOfLines={1} style={[st.statLbl, { color: theme.muted }]}>
              {item.label}
            </Text>
          </View>
        );
      })}
    </View>
  );
}

/** Prominent Hero Live Ride Card for active/next ride leg (student & parent). */
export function HeroRideCard({
  trip,
  kind,
  eyebrow,
  children,
}: {
  trip: RideLegData;
  kind: InstitutionKind;
  eyebrow?: string;
  children?: ReactNode;
}) {
  const theme = useTheme();
  const liveLocationOn = useFeatures().live_location;
  const stage = resolveStage(trip);
  const meta = stagePresentation(stage);
  const accentFg = toneColors(theme, meta.accent).fg;
  const dirKey = trip.direction === "to_school" ? "dir.to_school" : "dir.from_school";
  const busText = [trip.bus_label, trip.bus_reg_no].filter(Boolean).join(" · ");
  const stopName = liveLocationOn ? trip.stop?.name : undefined;

  return (
    <View
      style={[
        st.heroCard,
        {
          backgroundColor: "#20309A",
          borderColor: theme.dark ? "rgba(255, 255, 255, 0.22)" : "#18247A",
        },
      ]}
    >
      <View style={st.heroTop}>
        <View style={st.dirRow}>
          <Ionicons
            name={trip.direction === "to_school" ? "sunny-outline" : "home-outline"}
            size={14}
            color={accentFg ? "#FFFFFF" : "#FFFFFF"}
          />
          <Text style={[st.eyebrow, { color: "rgba(255, 255, 255, 0.84)" }]}>
            {eyebrow ? `${eyebrow} · ${tk(dirKey, kind)}` : tk(dirKey, kind)}
          </Text>
        </View>
        <StatusPill label={t(meta.labelKey)} tone={meta.tone} pulse={meta.pulse} />
      </View>

      <Text style={[st.heroRoute, { color: "#FFFFFF" }]}>
        {trip.route.code} · {trip.route.name}
      </Text>

      <View style={st.heroMetaWrap}>
        <View style={st.metaLine}>
          <Ionicons name="time-outline" size={14} color="rgba(255, 255, 255, 0.78)" />
          <Text style={[st.metaText, st.tabular, { color: "rgba(255, 255, 255, 0.90)" }]}>
            {stopName && trip.stop
              ? `${stopName} · ${plannedAt(trip.planned_start, trip.stop.planned_offset_s)}`
              : trip.stop
                ? plannedAt(trip.planned_start, trip.stop.planned_offset_s)
                : trip.planned_start}
          </Text>
        </View>
        {busText ? (
          <View style={st.metaLine}>
            <Ionicons name="bus-outline" size={14} color="rgba(255, 255, 255, 0.78)" />
            <Text style={[st.metaText, { color: "#FFFFFF" }]}>{busText}</Text>
          </View>
        ) : null}
        {trip.driver_name ? (
          <View style={st.metaLine}>
            <Ionicons name="person-outline" size={14} color="rgba(255, 255, 255, 0.78)" />
            <Text style={[st.metaText, { color: "rgba(255, 255, 255, 0.88)" }]}>
              {tf("ride.driverLabel", { name: trip.driver_name })}
            </Text>
          </View>
        ) : null}
      </View>

      {children ? <View style={st.heroActions}>{children}</View> : null}
    </View>
  );
}

type StepState = "done" | "active" | "pending" | "skipped";

/** Clean 3-step vertical timeline for one leg: Scheduled → Boarded → Arrived / Dropped. */
export function JourneyStepper({ trip }: { trip: RideLegData }) {
  const theme = useTheme();
  const liveLocationOn = useFeatures().live_location;
  const stopName = liveLocationOn ? trip.stop?.name : undefined;
  const stage = resolveStage(trip);
  const pickupTime = trip.stop
    ? plannedAt(trip.planned_start, trip.stop.planned_offset_s)
    : trip.planned_start;
  const boardedTime = istTime(trip.boarded_at);
  const arrivedTime = istTime(trip.alighted_at ?? trip.ended_at);
  const skipRest = stage === "absent" || stage === "cancelled";

  const step1State: StepState = skipRest
    ? "skipped"
    : trip.boarded_at || stage === "in_transit" || stage === "completed" || trip.started_at
      ? "done"
      : "active";

  const step2State: StepState = skipRest
    ? "skipped"
    : trip.boarded_at
      ? "done"
      : stage === "in_transit"
        ? "active"
        : "pending";

  const step3State: StepState = skipRest
    ? "skipped"
    : trip.alighted_at || stage === "completed"
      ? "done"
      : stage === "boarded"
        ? "active"
        : "pending";

  const steps: { title: string; detail: string; state: StepState }[] = [
    {
      title: t("ride.step.scheduled"),
      detail: stopName ? `${pickupTime} · ${stopName}` : pickupTime,
      state: step1State,
    },
    {
      title: t("ride.step.boarded"),
      detail: skipRest
        ? t("ride.step.skipped")
        : boardedTime || t("ride.step.pending"),
      state: step2State,
    },
    {
      title: t("ride.step.arrived"),
      detail: skipRest
        ? t("ride.step.skipped")
        : arrivedTime || t("ride.step.pending"),
      state: step3State,
    },
  ];

  const dotColor = (state: StepState): string => {
    if (state === "done") return theme.green;
    if (state === "active") return theme.signal;
    if (state === "skipped") return theme.amber;
    return theme.border;
  };

  return (
    <View style={st.stepper}>
      {steps.map((step, idx) => {
        const last = idx === steps.length - 1;
        const dc = dotColor(step.state);
        return (
          <View key={step.title} style={st.stepRow}>
            <View style={st.rail}>
              <View
                style={[
                  st.dot,
                  {
                    backgroundColor: step.state === "pending" ? theme.surfaceSubtle : dc,
                    borderColor: dc,
                  },
                ]}
              />
              {!last ? (
                <View
                  style={[
                    st.connector,
                    { backgroundColor: step.state === "done" ? theme.green : theme.border },
                  ]}
                />
              ) : null}
            </View>
            <View style={[st.stepBody, !last && st.stepGap]}>
              <Text
                style={[
                  st.stepTitle,
                  {
                    color:
                      step.state === "pending"
                        ? theme.muted
                        : step.state === "skipped"
                          ? theme.amber
                          : theme.ink,
                  },
                ]}
              >
                {step.title}
              </Text>
              <Text style={[st.stepDetail, st.tabular, { color: theme.sub }]}>{step.detail}</Text>
            </View>
          </View>
        );
      })}
    </View>
  );
}

const st = StyleSheet.create({
  tabular: { fontVariant: ["tabular-nums"] },
  statStrip: {
    flexDirection: "row",
    borderRadius: 14,
    borderWidth: 1,
    overflow: "hidden",
  },
  statCell: {
    flex: 1,
    alignItems: "center",
    justifyContent: "center",
    paddingVertical: 11,
    paddingHorizontal: 6,
    gap: 2,
  },
  statVal: {
    fontSize: 17,
    ...bold("800"),
    fontVariant: ["tabular-nums"],
  },
  statLbl: {
    fontSize: 11,
    ...bold("600"),
  },
  heroCard: {
    borderRadius: 14,
    borderWidth: 1,
    padding: 16,
    gap: 10,
  },
  heroTop: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 8,
    flexWrap: "wrap",
  },
  dirRow: { flexDirection: "row", alignItems: "center", gap: 5 },
  eyebrow: { fontSize: 12, ...bold("700"), textTransform: "uppercase", letterSpacing: 0.4 },
  heroRoute: { fontSize: 20, ...bold("800"), letterSpacing: -0.2 },
  heroMetaWrap: { gap: 5 },
  metaLine: { flexDirection: "row", alignItems: "center", gap: 7 },
  metaText: { fontSize: 14, ...bold("600"), flexShrink: 1 },
  heroActions: { marginTop: 4 },
  stepper: { paddingTop: 4 },
  stepRow: { flexDirection: "row", alignItems: "stretch", gap: 10 },
  rail: { width: 16, alignItems: "center" },
  dot: { width: 11, height: 11, borderRadius: 6, borderWidth: 2, marginTop: 4 },
  connector: { width: 2, flex: 1, minHeight: 16, marginVertical: 2 },
  stepBody: { flex: 1 },
  stepGap: { paddingBottom: 10 },
  stepTitle: { fontSize: 13, ...bold("700") },
  stepDetail: { fontSize: 13, marginTop: 1 },
});
