import Ionicons from "@expo/vector-icons/Ionicons";
import { router } from "expo-router";
import { useState } from "react";
import { StyleSheet, TextInput, View } from "react-native";
import { ApiError } from "../../src/api/parent";
import {
  useCancelStudentAbsence,
  useCreateStudentAbsence,
  useStudentAbsences,
  useStudentHome,
} from "../../src/api/student";
import { useFeatures, useInstitutionKind } from "../../src/features";
import { t, tk } from "../../src/i18n";
import { addDays, errorKey } from "../../src/parent/format";
import { useScreenActive } from "../../src/parent/useScreenActive";
import { pickHeroTrip } from "../../src/student/format";
import { bold } from "../../src/ui/font";
import {
  Avatar,
  Button,
  Card,
  Chips,
  Empty,
  H,
  Line,
  Page,
  Section,
  StatusPill,
  s,
} from "../../src/ui/kit";
import { HeroRideCard, JourneyStepper, RideStatStrip, stagePresentation } from "../../src/ui/ride";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

type DirectionChoice = "to_school" | "from_school" | "both";

export default function StudentHomeScreen() {
  const theme = useTheme();
  const active = useScreenActive();
  const features = useFeatures();
  const kind = useInstitutionKind();
  const homeQ = useStudentHome(active);
  const home = homeQ.data;
  const selfAbsenceOn = Boolean(home?.self_absence_enabled);
  const absencesQ = useStudentAbsences(selfAbsenceOn);
  const createAbsence = useCreateStudentAbsence();
  const cancelAbsence = useCancelStudentAbsence();

  const [selectedDate, setSelectedDate] = useState<string>("");
  const [direction, setDirection] = useState<DirectionChoice>("both");
  const [reason, setReason] = useState("");
  const [savedBanner, setSavedBanner] = useState(false);

  const effectiveDate = selectedDate || home?.today || "";
  const dateOptions = home
    ? Array.from({ length: 7 }, (_, i) => {
        const d = addDays(home.today, i);
        return { value: d, label: i === 0 ? `${t("absence.today")} (${d.slice(5)})` : d.slice(5) };
      })
    : [];

  const trips = home?.trips ?? [];
  const activeLegs = trips.filter((tr) => tr.status !== "none");
  const heroTrip = pickHeroTrip(activeLegs.length > 0 ? activeLegs : trips);
  const student = home?.student;
  const cardStat = student?.card_last4 ? `••••${student.card_last4}` : "—";
  const absences = absencesQ.data?.items ?? [];

  const submitAbsence = () => {
    if (!home || !effectiveDate || createAbsence.isPending) return;
    setSavedBanner(false);
    const trimmed = reason.trim();
    createAbsence.mutate(
      {
        date: effectiveDate,
        direction,
        ...(trimmed ? { reason: trimmed } : {}),
      },
      {
        onSuccess: () => {
          setReason("");
          setSavedBanner(true);
        },
      },
    );
  };

  const absenceErrCode =
    createAbsence.error instanceof ApiError
      ? createAbsence.error.code
      : cancelAbsence.error instanceof ApiError
        ? cancelAbsence.error.code
        : undefined;

  return (
    <Page q={homeQ} hasData={Boolean(home)}>
      {student ? (
        <View style={st.profileRow}>
          <Avatar name={student.name} tone="primary" size={44} />
          <View style={s.grow}>
            <H>{student.name}</H>
            <Text style={[st.profileSub, { color: theme.sub }]}>
              {`${student.campus_name} · ${`${student.class_name} ${student.section}`.trim()}`}
            </Text>
          </View>
        </View>
      ) : null}

      {heroTrip && heroTrip.status !== "none" ? (
        <HeroRideCard trip={heroTrip} kind={kind} eyebrow={t("ride.nextRide")}>
          {features.live_location && heroTrip.status === "started" ? (
            <Button
              compact
              kind="primary"
              icon="navigate-outline"
              label="home.trackBus"
              onPress={() =>
                router.push({
                  pathname: "/(student)/student-tracking",
                  params: { route_id: String(heroTrip.route.id) },
                })
              }
            />
          ) : null}
        </HeroRideCard>
      ) : (
        <Empty text="ride.noLegToday" icon="bus-outline" />
      )}

      <RideStatStrip
        items={[
          { label: t("ride.stat.legs"), value: activeLegs.length, tone: "primary" },
          {
            label: t("ride.stat.uhfCard"),
            value: cardStat,
            tone: student?.card_last4 ? "green" : "neutral",
          },
          {
            label: t("ride.stat.unread"),
            value: home?.unread_notifications ?? 0,
            tone: (home?.unread_notifications ?? 0) > 0 ? "amber" : "neutral",
          },
        ]}
      />

      {activeLegs.map((trip) => {
        const meta = stagePresentation(trip.stage);
        const dirKey = trip.direction === "to_school" ? "dir.to_school" : "dir.from_school";
        const busText = [trip.bus_label, trip.bus_reg_no].filter(Boolean).join(" · ");
        return (
          <Card key={trip.direction} accent={meta.accent}>
            <View style={st.legHead}>
              <View style={st.legDir}>
                <Ionicons
                  name={trip.direction === "to_school" ? "sunny-outline" : "home-outline"}
                  size={15}
                  color={theme.sub}
                />
                <Text style={[st.legTitle, { color: theme.ink }]}>{tk(dirKey, kind)}</Text>
              </View>
              <StatusPill label={t(meta.labelKey)} tone={meta.tone} pulse={meta.pulse} />
            </View>
            <Text style={[st.legRoute, { color: theme.sub }]}>
              {`${trip.route.code} · ${trip.route.name}${busText ? ` · ${busText}` : ""}`}
            </Text>
            <JourneyStepper trip={trip} />
          </Card>
        );
      })}

      {selfAbsenceOn ? (
        <>
          <Section title="student.home.selfAbsenceTitle" />
          <Card accent="amber">
            <Text style={[st.notifyHint, { color: theme.sub }]}>
              {t("student.home.selfAbsenceNotifyHint")}
            </Text>
            <Text style={[st.cutoffHint, { color: theme.muted }]}>{t("absence.cutoffHint")}</Text>
            {dateOptions.length > 0 ? (
              <Chips<string>
                options={dateOptions}
                value={effectiveDate}
                onChange={(d) => {
                  setSavedBanner(false);
                  setSelectedDate(d);
                }}
              />
            ) : null}
            <Chips<DirectionChoice>
              options={[
                { value: "to_school", label: tk("dir.to_school", kind) },
                { value: "from_school", label: tk("dir.from_school", kind) },
                { value: "both", label: t("dir.both") },
              ]}
              value={direction}
              onChange={(v) => {
                setSavedBanner(false);
                setDirection(v);
              }}
            />
            <TextInput
              style={[
                s.input,
                {
                  color: theme.ink,
                  backgroundColor: theme.surfaceSubtle,
                  borderColor: theme.border,
                },
              ]}
              value={reason}
              onChangeText={setReason}
              placeholder={t("absence.reasonHint")}
              placeholderTextColor={theme.placeholder}
              maxLength={120}
              accessibilityLabel={t("absence.reason")}
            />
            {absenceErrCode || createAbsence.isError || cancelAbsence.isError ? (
              <Text style={[s.error, { color: theme.red }]}>{t(errorKey(absenceErrCode))}</Text>
            ) : null}
            {savedBanner ? (
              <Text style={[s.ok, { color: theme.green }]}>{t("student.home.absenceSaved")}</Text>
            ) : null}
            <Button
              label="absence.submit"
              icon="calendar-outline"
              busy={createAbsence.isPending}
              onPress={submitAbsence}
            />
          </Card>

          <Section title="student.home.standingAbsences" />
          {absences.length === 0 ? (
            <Card>
              <Line tone="sub">{t("student.home.noAbsences")}</Line>
            </Card>
          ) : (
            absences.map((a) => (
              <Card key={a.id}>
                <View style={st.absenceHead}>
                  <View style={s.grow}>
                    <Text style={[st.absenceDate, { color: theme.ink }]}>{a.on_date}</Text>
                    <Text style={[st.absenceSub, { color: theme.sub }]}>
                      {a.direction === "both"
                        ? t("dir.both")
                        : tk(a.direction === "to_school" ? "dir.to_school" : "dir.from_school", kind)}
                    </Text>
                  </View>
                  <StatusPill
                    label={t(
                      a.by_student ? "student.home.markedBySelf" : "student.home.markedByParent",
                    )}
                    tone={a.by_student ? "primary" : "neutral"}
                  />
                </View>
                {a.reason ? <Line tone="sub">{a.reason}</Line> : null}
                {a.by_student ? (
                  <Button
                    compact
                    kind="outline"
                    icon="close-circle-outline"
                    label="student.home.cancelAbsence"
                    busy={cancelAbsence.isPending && cancelAbsence.variables === a.id}
                    onPress={() => cancelAbsence.mutate(a.id)}
                  />
                ) : null}
              </Card>
            ))
          )}
        </>
      ) : null}
    </Page>
  );
}

const st = StyleSheet.create({
  profileRow: { flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 2 },
  profileSub: { fontSize: 13, marginTop: 2 },
  legHead: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 8,
    flexWrap: "wrap",
  },
  legDir: { flexDirection: "row", alignItems: "center", gap: 6 },
  legTitle: { fontSize: 15, ...bold("700") },
  legRoute: { fontSize: 13, ...bold("600") },
  notifyHint: { fontSize: 13, lineHeight: 19 },
  cutoffHint: { fontSize: 12, lineHeight: 17 },
  absenceHead: { flexDirection: "row", alignItems: "center", gap: 10 },
  absenceDate: { fontSize: 15, ...bold("700"), fontVariant: ["tabular-nums"] },
  absenceSub: { fontSize: 13, marginTop: 2 },
});
