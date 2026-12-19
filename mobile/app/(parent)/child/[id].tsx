import { router, useLocalSearchParams } from "expo-router";
import { View } from "react-native";
import { ApiError, useCancelAbsence, useChild } from "../../../src/api/parent";
import { useFeatures } from "../../../src/features";
import { t } from "../../../src/i18n";
import { errorKey, istDate, istTime, plannedAt } from "../../../src/parent/format";
import { Button, Card, Empty, H, Line, Page, PhotoLink, Section, s } from "../../../src/ui/kit";
import { Text } from "../../../src/ui/text";

/** A child's card: routes and stop, other guardians, standing absences (cancel), the last 14 days of boardings. */
export default function ChildScreen() {
  const id = Number(useLocalSearchParams<{ id: string }>().id) || 0;
  const q = useChild(id);
  const features = useFeatures();
  const cancel = useCancelAbsence(id);
  const c = q.data;

  return (
    <Page q={q} hasData={Boolean(c)}>
      {c ? (
        <>
          <Card>
            <H>{c.name}</H>
            <Text style={{ color: "#475569" }}>
              {c.class_name} {c.section}
            </Text>
          </Card>

          <Section title="child.routes" />
          {(c.routes ?? []).length === 0 ? <Empty text="home.noRoute" /> : null}
          {(c.routes ?? []).map((r) => (
            <Card key={r.direction}>
              <Line>
                {t(r.direction === "to_school" ? "dir.to_school" : "dir.from_school")} ·{" "}
                {r.route.code} {r.route.name}
              </Line>
              {r.stop ? (
                <Line tone="sub">
                  {r.stop.name} · {plannedAt(r.planned_start, r.stop.planned_offset_s)}
                </Line>
              ) : (
                <Line tone="sub">{t("child.noStop")}</Line>
              )}
            </Card>
          ))}

          <Section title="child.absences" />
          {cancel.error ? (
            <Text style={s.error}>
              {t(errorKey(cancel.error instanceof ApiError ? cancel.error.code : undefined))}
            </Text>
          ) : null}
          {(c.absences ?? []).length === 0 ? <Empty text="child.noAbsences" /> : null}
          {(c.absences ?? []).map((a) => (
            <Card key={a.id}>
              <Line>
                {a.on_date} · {t(`dir.${a.direction}`)}
              </Line>
              {a.reason ? <Line tone="sub">{a.reason}</Line> : null}
              <Button
                kind="soft"
                label="child.cancelAbsence"
                busy={cancel.isPending && cancel.variables === a.id}
                onPress={() => cancel.mutate(a.id)}
              />
            </Card>
          ))}
          <Button
            label="home.markAbsent"
            onPress={() =>
              router.push({ pathname: "/(parent)/absence", params: { student_id: String(c.id) } })
            }
          />

          {(c.guardians ?? []).length ? <Section title="child.guardians" /> : null}
          {(c.guardians ?? []).map((g) => (
            <Card key={`${g.name}-${g.relation}`}>
              <Line>
                {g.name} · {g.relation}
                {g.is_primary ? ` · ${t("child.primary")}` : ""}
              </Line>
            </Card>
          ))}

          <Section title="child.boardings" />
          {(c.boardings ?? []).length === 0 ? <Empty text="child.noBoardings" /> : null}
          {(c.boardings ?? []).map((b) => (
            <Card
              key={b.id}
              onPress={() =>
                router.push({ pathname: "/(parent)/trip/[id]", params: { id: String(b.trip_id) } })
              }
            >
              <View style={s.row}>
                <Line tone={b.kind === "board" ? "green" : "blue"}>
                  {t(b.kind === "board" ? "event.board" : "event.alight")}
                </Line>
                <Text style={{ color: "#475569" }}>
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
