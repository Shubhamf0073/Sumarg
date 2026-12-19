import { useLocalSearchParams } from "expo-router";
import { useState } from "react";
import { Modal, Pressable, StyleSheet, TextInput, View } from "react-native";
import {
  type CrewStudent,
  type CrewTrip,
  type Inspection,
  type MarkRequest,
  type MarkResult,
  useEndTrip,
  useInspection,
  useMark,
  useStartTrip,
  useToday,
} from "../../src/api/crew";
import { ApiError } from "../../src/api/parent";
import { CameraSheet } from "../../src/driver/CameraSheet";
import { actions, newKey, type Place, pickTrip, placeOf, tally } from "../../src/driver/logic";
import { phonePosition } from "../../src/driver/position";
import { SosButton } from "../../src/driver/SosButton";
import { useFeatures } from "../../src/features";
import { type StringKey, t, tf } from "../../src/i18n";
import { errorKey, plannedAt } from "../../src/parent/format";
import { bold } from "../../src/ui/font";
import { Button, C, Card, Chips, Empty, H, Line, Page, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

const codeOf = (e: unknown) => (e instanceof ApiError ? e.code : undefined);

/**
 * One trip (the one opened from Home, else the running one): the driver's safety check and start/end, the stop list
 * with each child's state, and manual marks by hand or by the ID card's QR when a card fails (driver or attendant).
 */
export default function Trip() {
  const { id } = useLocalSearchParams<{ id?: string }>();
  const q = useToday();
  const trip = pickTrip(q.data?.trips ?? [], Number(id) || undefined);
  return (
    <Page q={q} hasData={!!q.data}>
      {trip ? <TripBody key={trip.id} trip={trip} /> : <Empty text="crew.pickTrip" />}
    </Page>
  );
}

function TripBody({ trip }: { trip: CrewTrip }) {
  const can = actions(trip);
  const n = tally(trip);
  return (
    <>
      <Card>
        <H>
          {trip.route.code} · {trip.route.name}
        </H>
        <Line tone="sub">
          {trip.bus} · {t(`dir.${trip.route.direction}`)} ·{" "}
          {tf("crew.starts", { time: trip.planned_start })}
        </Line>
        <Line tone={trip.status === "started" ? "green" : "sub"}>
          {t(`crew.status.${trip.status}`)} · {t(`crew.role.${trip.role}`)}
        </Line>
        {trip.status !== "cancelled" ? <Line>{tf("crew.tally", n)}</Line> : null}
      </Card>
      {can.inspect ? <InspectionCard trip={trip} /> : null}
      {can.start || can.inspect ? <StartCard trip={trip} enabled={can.start} /> : null}
      {can.mark ? <Marking trip={trip} /> : <Stops trip={trip} />}
      {can.end ? <EndCard trip={trip} /> : null}
      <SosButton tripId={trip.status === "started" ? trip.id : undefined} />
    </>
  );
}

const CHECKS = ["tyres", "brakes", "lights", "emkit", "fire", "firstaid", "other"] as const;
type Check = (typeof CHECKS)[number];

function InspectionCard({ trip }: { trip: CrewTrip }) {
  const save = useInspection(trip.id);
  const [items, setItems] = useState<Record<Check, "ok" | "fail">>(
    () => Object.fromEntries(CHECKS.map((c) => [c, "ok"])) as Record<Check, "ok" | "fail">,
  );
  const [notes, setNotes] = useState("");
  const state: StringKey | null = trip.inspection_overridden
    ? "crew.inspect.overridden"
    : trip.inspection_ok === true
      ? "crew.inspect.passed"
      : trip.inspection_ok === false
        ? "crew.inspect.failed"
        : null;
  const options = [
    { value: "ok" as const, label: t("crew.inspect.ok") },
    { value: "fail" as const, label: t("crew.inspect.fail") },
  ];
  return (
    <Card>
      <H>{t("crew.inspection")}</H>
      {state ? (
        <Line tone={trip.inspection_ok === false && !trip.inspection_overridden ? "red" : "green"}>
          {t(state)}
        </Line>
      ) : null}
      {CHECKS.map((c) => (
        <View key={c}>
          <Text style={s.label}>{t(`crew.inspect.${c}`)}</Text>
          <Chips
            options={options}
            value={items[c]}
            onChange={(v) => setItems((x) => ({ ...x, [c]: v }))}
          />
        </View>
      ))}
      <Text style={s.label}>{t("crew.inspect.notes")}</Text>
      <TextInput style={s.input} value={notes} onChangeText={setNotes} maxLength={500} multiline />
      {save.isError ? <Text style={s.error}>{t(errorKey(codeOf(save.error)))}</Text> : null}
      <Button
        label="crew.inspect.submit"
        kind={trip.inspection_ok === null ? "primary" : "soft"}
        busy={save.isPending}
        onPress={() =>
          save.mutate({ items, ...(notes.trim() ? { notes: notes.trim() } : {}) } as Inspection)
        }
      />
    </Card>
  );
}

function StartCard({ trip, enabled }: { trip: CrewTrip; enabled: boolean }) {
  const start = useStartTrip(trip.id);
  const busy = codeOf(start.error) === "trip_running";
  return (
    <Card>
      {busy ? (
        <>
          <Line>{t("crew.runningOther")}</Line>
          <Button
            kind="danger"
            label="crew.endAndStart"
            busy={start.isPending}
            onPress={() => start.mutate(true)}
          />
          <Button kind="soft" label="crew.cancel" onPress={() => start.reset()} />
        </>
      ) : (
        <>
          {start.isError ? <Text style={s.error}>{t(errorKey(codeOf(start.error)))}</Text> : null}
          <Button
            label="crew.start"
            disabled={!enabled}
            busy={start.isPending}
            onPress={() => start.mutate(false)}
          />
        </>
      )}
    </Card>
  );
}

function EndCard({ trip }: { trip: CrewTrip }) {
  const end = useEndTrip(trip.id);
  const [confirm, setConfirm] = useState(false);
  return (
    <Card>
      {end.isError ? <Text style={s.error}>{t(errorKey(codeOf(end.error)))}</Text> : null}
      {confirm ? (
        <>
          <Line>{t("crew.endConfirm")}</Line>
          <Button
            kind="danger"
            label="crew.endYes"
            busy={end.isPending}
            onPress={() => end.mutate()}
          />
          <Button kind="soft" label="crew.cancel" onPress={() => setConfirm(false)} />
        </>
      ) : (
        <Button kind="danger" label="crew.end" onPress={() => setConfirm(true)} />
      )}
    </Card>
  );
}

const RESULT: Record<MarkResult["result"], StringKey> = {
  board: "crew.result.board",
  alight: "crew.result.alight",
  duplicate: "crew.result.duplicate",
};

/** Marks on the running trip: tap a child (reason sheet) or scan the ID card's QR. One key per mark attempt. */
function Marking({ trip }: { trip: CrewTrip }) {
  const mark = useMark(trip.id);
  const features = useFeatures();
  const [who, setWho] = useState<{ student: CrewStudent; key: string } | null>(null);
  const [reason, setReason] = useState<"card_forgotten" | "reader_fault">("card_forgotten");
  const [scan, setScan] = useState(false);
  const [qr, setQr] = useState<{ data: string; key: string } | null>(null);

  const send = async (key: string, body: MarkRequest, studentId?: number, after?: () => void) => {
    // Rev R until M8R.2: no stop names for parents (docs/05 §3), so no phone position for the server to match a stop.
    const pos = features.live_location ? await phonePosition(false) : undefined;
    mark.mutate({ key, body: { ...body, ...(pos ?? {}) }, studentId }, { onSuccess: after });
  };
  const onQR = (data: string) => {
    setScan(false);
    const next = { data, key: newKey() };
    setQr(next);
    void send(next.key, { reason: "qr", qr: data });
  };

  return (
    <>
      <Card>
        <Line tone="sub">{t("crew.markHint")}</Line>
        <Button label="crew.scanQR" kind="soft" onPress={() => setScan(true)} />
        {mark.isSuccess && !who ? <Line tone="green">{t(RESULT[mark.data.result])}</Line> : null}
        {mark.isError && !who ? (
          <Text style={s.error}>{t(errorKey(codeOf(mark.error)))}</Text>
        ) : null}
        {mark.isError && !who && qr ? (
          // Retry the same scan with the same key: the server records it once.
          <Button
            kind="soft"
            label="crew.mark"
            busy={mark.isPending}
            onPress={() => void send(qr.key, { reason: "qr", qr: qr.data })}
          />
        ) : null}
      </Card>
      <Stops
        trip={trip}
        onPick={(student) => {
          mark.reset();
          setWho({ student, key: newKey() });
        }}
      />
      <CameraSheet mode="qr" visible={scan} onClose={() => setScan(false)} onQR={onQR} />
      <Modal
        visible={who !== null}
        transparent
        animationType="fade"
        onRequestClose={() => setWho(null)}
      >
        <View style={st.shade}>
          <View style={[s.card, st.sheet]}>
            <H>{who ? tf("crew.markTitle", { name: who.student.first_name }) : ""}</H>
            <Text style={s.label}>{t("crew.markWhy")}</Text>
            <Chips
              options={(["card_forgotten", "reader_fault"] as const).map((r) => ({
                value: r,
                label: t(`crew.reason.${r}`),
              }))}
              value={reason}
              onChange={setReason}
            />
            {mark.isError ? <Text style={s.error}>{t(errorKey(codeOf(mark.error)))}</Text> : null}
            <Button
              label="crew.mark"
              busy={mark.isPending}
              onPress={() =>
                who &&
                void send(who.key, { reason, student_id: who.student.id }, who.student.id, () =>
                  setWho(null),
                )
              }
            />
            <Button
              kind="soft"
              label="crew.cancel"
              disabled={mark.isPending}
              onPress={() => setWho(null)}
            />
          </View>
        </View>
      </Modal>
    </>
  );
}

const PLACE_TONE: Record<Place, string> = {
  on: C.green,
  off: C.blue,
  absent: C.amber,
  waiting: C.sub,
};

function Stops({ trip, onPick }: { trip: CrewTrip; onPick?: (s: CrewStudent) => void }) {
  return (
    <>
      {(trip.stops ?? []).map((st) => (
        <Card key={st.id}>
          <View style={s.row}>
            <View style={s.grow}>
              <H>
                {st.seq}. {st.name}
              </H>
            </View>
            <Line tone="sub" time>
              {plannedAt(trip.planned_start, st.planned_offset_s)}
            </Line>
          </View>
          {(st.students ?? []).map((k) => (
            <StudentRow key={k.id} student={k} onPick={onPick} />
          ))}
        </Card>
      ))}
      {(trip.off_stop ?? []).length > 0 ? (
        <Card>
          <H>{t("crew.offStop")}</H>
          {(trip.off_stop ?? []).map((k) => (
            <StudentRow key={k.id} student={k} onPick={onPick} />
          ))}
        </Card>
      ) : null}
    </>
  );
}

function StudentRow({
  student,
  onPick,
}: {
  student: CrewStudent;
  onPick?: (s: CrewStudent) => void;
}) {
  const place = placeOf(student);
  const body = (
    <View style={st.kid}>
      <View style={s.grow}>
        <Text style={s.line}>
          {student.first_name} · {student.class_name}
          {student.section ? ` ${student.section}` : ""}
        </Text>
        {student.special_needs_note ? <Line tone="amber">{student.special_needs_note}</Line> : null}
      </View>
      <Text style={[st.badge, { color: PLACE_TONE[place] }]}>{t(`crew.place.${place}`)}</Text>
    </View>
  );
  if (!onPick) return body;
  return (
    <Pressable
      accessibilityRole="button"
      onPress={() => onPick(student)}
      style={({ pressed }) => pressed && s.pressed}
    >
      {body}
    </Pressable>
  );
}

const st = StyleSheet.create({
  shade: { flex: 1, backgroundColor: "rgba(15,23,42,0.6)", justifyContent: "center", padding: 16 },
  sheet: { gap: 10 },
  kid: {
    flexDirection: "row",
    alignItems: "center",
    gap: 8,
    minHeight: 50,
    borderTopWidth: 1,
    borderTopColor: C.line,
    paddingVertical: 6,
  },
  badge: { fontSize: 14, ...bold("700") },
});
