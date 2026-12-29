import Ionicons from "@expo/vector-icons/Ionicons";
import { useEffect, useRef, useState } from "react";
import { Animated, StyleSheet, View } from "react-native";
import { useStudentHome } from "../../src/api/student";
import { useFeatures, useInstitutionKind } from "../../src/features";
import { t, tk } from "../../src/i18n";
import { useScreenActive } from "../../src/parent/useScreenActive";
import { computeClockOffsetMs, istLiveStamp } from "../../src/student/format";
import { bold } from "../../src/ui/font";
import { Avatar, Card, Line, Page, Section, StatusPill } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

const IS_TEST = typeof process !== "undefined" && Boolean(process.env?.JEST_WORKER_ID);

/** Anti-screenshot live-ticking IST Digital Campus Bus Pass (ADR A40/A41). */
export default function StudentPassScreen() {
  const theme = useTheme();
  const active = useScreenActive();
  useFeatures();
  const kind = useInstitutionKind();
  const homeQ = useStudentHome(active);
  const home = homeQ.data;
  const student = home?.student;

  const [clock, setClock] = useState<{ offsetMs: number; nowMs: number }>(() => ({
    offsetMs: 0,
    nowMs: Date.now(),
  }));
  const pulse = useRef(new Animated.Value(1)).current;

  useEffect(() => {
    const now = Date.now();
    setClock({
      offsetMs: computeClockOffsetMs(student?.server_time, now),
      nowMs: now,
    });
  }, [student?.server_time]);

  useEffect(() => {
    if (!active) return;
    const id = setInterval(() => {
      setClock((prev) => ({ ...prev, nowMs: Date.now() }));
    }, 1000);
    return () => clearInterval(id);
  }, [active]);

  useEffect(() => {
    if (!active || IS_TEST) {
      pulse.setValue(1);
      return;
    }
    const loop = Animated.loop(
      Animated.sequence([
        Animated.timing(pulse, { toValue: 0.35, duration: 750, useNativeDriver: true }),
        Animated.timing(pulse, { toValue: 1, duration: 750, useNativeDriver: true }),
      ]),
    );
    loop.start();
    return () => {
      loop.stop();
      pulse.setValue(1);
    };
  }, [active, pulse]);

  const liveStamp = istLiveStamp(clock.nowMs + clock.offsetMs);
  const routes = (home?.trips ?? []).filter((tr) => tr.status !== "none");

  return (
    <Page q={homeQ} hasData={Boolean(home && student)}>
      {student ? (
        <View
          style={[
            st.passCard,
            {
              backgroundColor: theme.surface,
              borderColor: theme.border,
              borderTopColor: theme.primary,
            },
          ]}
        >
          {/* Deep Navy (#19235B Light / #0D111E Dark) credential crest with Signal Red (#C62828 / #DC2626) live IST seal */}
          <View style={[st.passHeader, { backgroundColor: theme.headerBg }]}>
            <View style={st.headerTextCol}>
              <Text style={[st.kicker, { color: "#FFFFFF" }]}>{t("pass.kicker")}</Text>
              <Text numberOfLines={1} style={[st.campusName, { color: "#FFFFFF" }]}>
                {student.campus_name}
              </Text>
            </View>
            <View style={[st.liveBadge, { backgroundColor: theme.signal, borderColor: "rgba(255, 255, 255, 0.28)" }]}>
              <Animated.View
                style={[st.liveDot, { backgroundColor: "#FFFFFF", opacity: pulse }]}
              />
              <Text style={[st.liveBadgeText, { color: "#FFFFFF" }]}>
                {t("pass.liveBadge")}
              </Text>
            </View>
          </View>

          {/* Identity body */}
          <View style={st.passBody}>
            <View style={st.identityRow}>
              <Avatar name={student.name} tone="primary" size={56} />
              <View style={st.identityText}>
                <Text style={[st.studentName, { color: theme.ink }]}>{student.name}</Text>
                <Text style={[st.classMeta, { color: theme.sub }]}>
                  {`${student.class_name} ${student.section}`.trim()}
                </Text>
                <View style={st.badgeGap}>
                  <StatusPill
                    label={t(student.transport ? "pass.active" : "pass.inactive")}
                    tone={student.transport ? "green" : "amber"}
                    icon={student.transport ? "checkmark-circle-outline" : "alert-circle-outline"}
                  />
                </View>
              </View>
            </View>

            <View style={[st.grid, { borderTopColor: theme.border }]}>
              <View style={st.cell}>
                <Text style={[st.cellLabel, { color: theme.muted }]}>
                  {tk("pass.admissionNo", kind)}
                </Text>
                <Text style={[st.cellValue, st.tabular, { color: theme.ink }]}>
                  {student.admission_no || "—"}
                </Text>
              </View>
              <View style={st.cell}>
                <Text style={[st.cellLabel, { color: theme.muted }]}>{t("pass.uhfCard")}</Text>
                <Text style={[st.cellValue, st.tabular, { color: theme.ink }]}>
                  {student.card_last4 ? `•••• ${student.card_last4}` : "—"}
                </Text>
              </View>
              <View style={st.cell}>
                <Text style={[st.cellLabel, { color: theme.muted }]}>{t("pass.campus")}</Text>
                <Text style={[st.cellValue, { color: theme.ink }]}>{student.campus_name}</Text>
              </View>
              <View style={st.cell}>
                <Text style={[st.cellLabel, { color: theme.muted }]}>
                  {t("pass.assignedRoutes")}
                </Text>
                <Text numberOfLines={1} style={[st.cellValue, st.tabular, { color: theme.ink }]}>
                  {routes.length > 0
                    ? Array.from(new Set(routes.map((tr) => tr.route.code))).join(" · ")
                    : "—"}
                </Text>
              </View>
            </View>

            {!student.card_last4 ? (
              <Text style={[st.noCardNote, { color: theme.muted }]}>{t("pass.noCard")}</Text>
            ) : null}
          </View>

          {/* Dashed ticket divider */}
          <View style={[st.perforation, { borderTopColor: theme.border }]} />

          {/* Live 1-second IST anti-screenshot verification bar */}
          <View style={[st.verifyBar, { backgroundColor: theme.surfaceSubtle }]}>
            <View style={st.clockRow}>
              <Ionicons name="shield-checkmark-outline" size={16} color={theme.primaryInk} />
              <Text testID="live-ist-clock" style={[st.clockText, { color: theme.ink }]}>
                {liveStamp}
              </Text>
            </View>
            <Text style={[st.antiCaption, { color: theme.muted }]}>
              {t("pass.antiScreenshot")}
            </Text>
          </View>
        </View>
      ) : null}

      <Section title="pass.assignedRoutes" />
      {routes.length === 0 ? (
        <Card>
          <Line tone="sub">{t("pass.noRoutes")}</Line>
        </Card>
      ) : (
        routes.map((tr) => {
          const busText = [tr.bus_label, tr.bus_reg_no].filter(Boolean).join(" · ");
          return (
            <Card key={tr.direction}>
              <View style={st.routeRow}>
                <View style={[st.routeIcon, { backgroundColor: theme.primarySoft }]}>
                  <Ionicons name="bus-outline" size={18} color={theme.primaryInk} />
                </View>
                <View style={{ flex: 1 }}>
                  <Text style={[st.routeTitle, { color: theme.ink }]}>
                    {`${tr.route.code} · ${tr.route.name}`}
                  </Text>
                  <Text style={[st.routeSub, { color: theme.sub }]}>
                    {tk(tr.direction === "to_school" ? "dir.to_school" : "dir.from_school", kind)}
                    {busText ? ` · ${busText}` : ""}
                  </Text>
                </View>
              </View>
            </Card>
          );
        })
      )}
    </Page>
  );
}

const st = StyleSheet.create({
  tabular: { fontVariant: ["tabular-nums"] },
  passCard: {
    borderRadius: 18,
    borderWidth: 1,
    overflow: "hidden",
  },
  passHeader: {
    paddingHorizontal: 18,
    paddingVertical: 15,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 10,
  },
  headerTextCol: { flex: 1, gap: 2 },
  kicker: { fontSize: 11, ...bold("700"), textTransform: "uppercase", letterSpacing: 0.7 },
  campusName: { fontSize: 16, ...bold("800") },
  liveBadge: {
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
    paddingHorizontal: 10,
    paddingVertical: 5,
    borderRadius: 999,
    borderWidth: 1,
    borderColor: "rgba(252, 252, 245, 0.35)",
  },
  liveDot: { width: 7, height: 7, borderRadius: 4 },
  liveBadgeText: { fontSize: 11, ...bold("800"), letterSpacing: 0.6 },
  passBody: { padding: 18, gap: 14 },
  identityRow: { flexDirection: "row", alignItems: "center", gap: 14 },
  identityText: { flex: 1, gap: 2 },
  studentName: { fontSize: 20, ...bold("800") },
  classMeta: { fontSize: 14, ...bold("600") },
  badgeGap: { marginTop: 4 },
  grid: {
    flexDirection: "row",
    flexWrap: "wrap",
    borderTopWidth: 1,
    paddingTop: 12,
    rowGap: 12,
    columnGap: 12,
  },
  cell: { width: "46%", flexGrow: 1, gap: 2 },
  cellWide: { width: "100%", gap: 2 },
  cellLabel: { fontSize: 11, ...bold("700"), textTransform: "uppercase", letterSpacing: 0.4 },
  cellValue: { fontSize: 15, ...bold("700") },
  noCardNote: { fontSize: 12 },
  perforation: { borderTopWidth: 1, borderStyle: "dashed" },
  verifyBar: {
    paddingHorizontal: 18,
    paddingVertical: 14,
    alignItems: "center",
    gap: 4,
  },
  clockRow: { flexDirection: "row", alignItems: "center", gap: 7 },
  clockText: {
    fontSize: 16,
    ...bold("800"),
    fontVariant: ["tabular-nums"],
    letterSpacing: 0.3,
  },
  antiCaption: { fontSize: 12, ...bold("600") },
  routeRow: { flexDirection: "row", alignItems: "center", gap: 12 },
  routeIcon: {
    width: 38,
    height: 38,
    borderRadius: 10,
    alignItems: "center",
    justifyContent: "center",
  },
  routeTitle: { fontSize: 15, ...bold("700") },
  routeSub: { fontSize: 13, marginTop: 2 },
});
