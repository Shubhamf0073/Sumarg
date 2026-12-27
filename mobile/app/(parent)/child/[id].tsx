import Ionicons from "@expo/vector-icons/Ionicons";
import { router, useLocalSearchParams } from "expo-router";
import { StyleSheet, View } from "react-native";
import { ApiError, useCancelAbsence, useChild } from "../../../src/api/parent";
import { useFeatures, useInstitutionKind } from "../../../src/features";
import { t, tk } from "../../../src/i18n";
import { errorKey, istDate, istTime, plannedAt } from "../../../src/parent/format";
import {
  Avatar,
  Button,
  Card,
  Empty,
  H,
  Line,
  Page,
  PhotoLink,
  Section,
  StatusPill,
  s,
} from "../../../src/ui/kit";
import { Text } from "../../../src/ui/text";
import { useTheme } from "../../../src/ui/theme";

/** A child's card: routes and stop, other guardians, standing absences (cancel), the last 14 days of boardings. */
export default function ChildScreen() {
  const theme = useTheme();
  const id = Number(useLocalSearchParams<{ id: string }>().id) || 0;
  const q = useChild(id);
  const features = useFeatures();
  const kind = useInstitutionKind();
  const cancel = useCancelAbsence(id);
  const c = q.data;

  return (
    <Page q={q} hasData={Boolean(c)}>
      {c ? (
        <>
          <Card accent="primary">
            <View style={s.row}>
              <Avatar name={c.name} size={54} />
              <View style={s.grow}>
                <H>{c.name}</H>
                <View style={st.pillRow}>
                  <StatusPill
                    label={`${tk("inst.classLabel", kind)}: ${c.class_name} ${c.section}`.trim()}
                    tone="primary"
                    icon="school-outline"
                  />
                </View>
              </View>
            </View>
          </Card>

          <Section title="child.routes" />
          {(c.routes ?? []).length === 0 ? <Empty text="home.noRoute" icon="bus-outline" /> : null}
          {(c.routes ?? []).map((r) => (
            <Card key={r.direction}>
              <View style={s.row}>
                <View style={[st.iconBadge, { backgroundColor: theme.blueSoft }]}>
                  <Ionicons
                    name={r.direction === "to_school" ? "sunny-outline" : "home-outline"}
                    size={18}
                    color={theme.blue}
                  />
                </View>
                <View style={s.grow}>
                  <Line>
                    {tk(r.direction === "to_school" ? "dir.to_school" : "dir.from_school", kind)} ·{" "}
                    {r.route.code} {r.route.name}
                  </Line>
                  {r.stop ? (
                    <Line tone="sub">
                      {r.stop.name} · {plannedAt(r.planned_start, r.stop.planned_offset_s)}
                    </Line>
                  ) : (
                    <Line tone="sub">{t("child.noStop")}</Line>
                  )}
                </View>
              </View>
            </Card>
          ))}

          <Section title="child.absences" />
          {cancel.error ? (
            <Text style={[s.error, { color: theme.red }]}>
              {t(errorKey(cancel.error instanceof ApiError ? cancel.error.code : undefined))}
            </Text>
          ) : null}
          {(c.absences ?? []).length === 0 ? (
            <Empty text="child.noAbsences" icon="calendar-outline" />
          ) : null}
          {(c.absences ?? []).map((a) => (
            <Card key={a.id} accent="amber">
              <View style={s.row}>
                <View style={s.grow}>
                  <Line>{a.on_date}</Line>
                  {a.reason ? <Line tone="sub">{a.reason}</Line> : null}
                </View>
                <StatusPill label={tk(`dir.${a.direction}`, kind)} tone="amber" />
              </View>
              <Button
                compact
                kind="outline"
                label="child.cancelAbsence"
                busy={cancel.isPending && cancel.variables === a.id}
                onPress={() => cancel.mutate(a.id)}
              />
            </Card>
          ))}
          <Button
            icon="calendar-outline"
            label="home.markAbsent"
            onPress={() =>
              router.push({ pathname: "/(parent)/absence", params: { student_id: String(c.id) } })
            }
          />

          {(c.guardians ?? []).length ? <Section title="child.guardians" /> : null}
          {(c.guardians ?? []).map((g) => (
            <Card key={`${g.name}-${g.relation}`}>
              <View style={s.row}>
                <Avatar name={g.name} tone="neutral" size={38} />
                <View style={s.grow}>
                  <Line>{g.name}</Line>
                  <Line tone="sub">{g.relation}</Line>
                </View>
                {g.is_primary ? <StatusPill label={t("child.primary")} tone="green" /> : null}
              </View>
            </Card>
          ))}

          <Section title="child.boardings" />
          {(c.boardings ?? []).length === 0 ? (
            <Empty text="child.noBoardings" icon="time-outline" />
          ) : null}
          {(c.boardings ?? []).map((b) => (
            <Card
              key={b.id}
              accent={b.kind === "board" ? "green" : "blue"}
              onPress={() =>
                router.push({ pathname: "/(parent)/trip/[id]", params: { id: String(b.trip_id) } })
              }
            >
              <View style={s.row}>
                <StatusPill
                  label={t(b.kind === "board" ? "event.board" : "event.alight")}
                  tone={b.kind === "board" ? "green" : "blue"}
                  icon={b.kind === "board" ? "log-in-outline" : "log-out-outline"}
                />
                <View style={s.grow} />
                <Text style={[st.time, { color: theme.sub }]}>
                  {istDate(b.at)} {istTime(b.at)}
                </Text>
              </View>
              {(() => {
                // No position on Rev R until M8R.2: no stop name, and no "away from a stop" on every boarding.
                const place =
                  b.stop_name ?? (features.live_location ? t("child.awayFromStop") : null);
                const manual = b.method === "manual" ? t("event.manual") : null;
                const sub = [place, manual].filter(Boolean).join(" · ");
                return sub ? <Line tone="sub">{sub}</Line> : null;
              })()}
              {features.boarding_photos && b.has_photo ? <PhotoLink boardingId={b.id} /> : null}
            </Card>
          ))}
        </>
      ) : null}
    </Page>
  );
}

const st = StyleSheet.create({
  pillRow: { marginTop: 6 },
  iconBadge: {
    width: 38,
    height: 38,
    borderRadius: 10,
    alignItems: "center",
    justifyContent: "center",
  },
  time: { fontSize: 13 },
});
