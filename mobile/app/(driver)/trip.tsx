import Ionicons from "@expo/vector-icons/Ionicons";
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
import { useFeatures, useInstitutionKind } from "../../src/features";
import { type StringKey, t, tf, tk } from "../../src/i18n";
import { errorKey, plannedAt } from "../../src/parent/format";
import { bold } from "../../src/ui/font";
import {
  Button,
  Card,
  Chips,
  Empty,
  H,
  Line,
  Page,
  Segmented,
  StatBar,
  StatusPill,
  s,
} from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { type Tone, useTheme } from "../../src/ui/theme";

const codeOf = (e: unknown) => (e instanceof ApiError ? e.code : undefined);

const STATUS_TONE: Record<CrewTrip["status"], Tone> = {
  scheduled: "neutral",
  started: "green",
  completed: "blue",
  cancelled: "red",
};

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
      {trip ? (
        <TripBody key={trip.id} trip={trip} />
      ) : (
        <Empty text="crew.pickTrip" icon="bus-outline" />
      )}
    </Page>
  );
}

function TripBody({ trip }: { trip: CrewTrip }) {
  const kind = useInstitutionKind();
  const can = actions(trip);
  const n = tally(trip);
  return (
    <>
      <Card accent={STATUS_TONE[trip.status]}>
        <View style={s.row}>
          <View style={s.grow}>
            <H>
              {trip.route.code} · {trip.route.name}
            </H>
          </View>
          <StatusPill label={t(`crew.status.${trip.status}`)} tone={STATUS_TONE[trip.status]} />
        </View>
        <Line tone="sub">
          {trip.bus} · {tk(`dir.${trip.route.direction}`, kind)} ·{" "}
          {tf("crew.starts", { time: trip.planned_start })}
        </Line>
        <Line tone="sub">{t(`crew.role.${trip.role}`)}</Line>
        {trip.status !== "cancelled" ? (
          <StatBar
            items={[
              { label: t("crew.place.on"), value: n.on, tone: "green" },
              { label: t("crew.place.off"), value: n.off, tone: "blue" },
              { label: t("crew.place.waiting"), value: n.waiting, tone: "sub" },
              { label: t("crew.place.absent"), value: n.absent, tone: "amber" },
            ]}
          />
        ) : null}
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
  const theme = useTheme();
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
    { value: "ok" as const, label: t("crew.inspect.ok"), tone: "green" as const },
    { value: "fail" as const, label: t("crew.inspect.fail"), tone: "red" as const },
  ];
  return (
    <Card>
      <View style={s.row}>
        <Ionicons name="shield-checkmark-outline" size={20} color={theme.primaryInk} />
        <H>{t("crew.inspection")}</H>
      </View>
      {state ? (
        <StatusPill
          label={t(state)}
          tone={trip.inspection_ok === false && !trip.inspection_overridden ? "red" : "green"}
          icon={
            trip.inspection_ok === false && !trip.inspection_overridden
              ? "alert-circle-outline"
              : "checkmark-circle-outline"
          }
        />
      ) : null}
      <View style={st.checkList}>
        {CHECKS.map((c, idx) => (
          <View
            key={c}
            style={[st.checkRow, idx > 0 && { borderTopWidth: 1, borderTopColor: theme.border }]}
          >
            <Text style={[st.checkLabel, { color: theme.ink }]}>{t(`crew.inspect.${c}`)}</Text>
            <View style={st.checkSeg}>
              <Segmented
                compact
                options={options}
                value={items[c]}
                onChange={(v) => setItems((x) => ({ ...x, [c]: v }))}
              />
            </View>
          </View>
        ))}
      </View>
      <Text style={[s.label, { color: theme.sub }]}>{t("crew.inspect.notes")}</Text>
      <TextInput
        style={[
          s.input,
          {
            backgroundColor: theme.surfaceSubtle,
            borderColor: theme.border,
            color: theme.ink,
          },
        ]}
        value={notes}
        onChangeText={setNotes}
        maxLength={500}
        multiline
        placeholderTextColor={theme.placeholder}
      />
      {save.isError ? (
        <Text style={[s.error, { color: theme.red }]}>{t(errorKey(codeOf(save.error)))}</Text>
      ) : null}
      <Button
        icon="checkmark-done-outline"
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
  const theme = useTheme();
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
          {!enabled ? (
            <View style={s.row}>
              <Ionicons name="information-circle-outline" size={18} color={theme.amber} />
              <View style={s.grow}>
                <Line tone="amber">{t("crew.inspectFirst")}</Line>
              </View>
            </View>
          ) : null}
          {start.isError ? (
            <Text style={[s.error, { color: theme.red }]}>{t(errorKey(codeOf(start.error)))}</Text>
          ) : null}
          <Button
            icon="play-outline"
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
  const theme = useTheme();
  const end = useEndTrip(trip.id);
  const [confirm, setConfirm] = useState(false);
  return (
    <Card>
      {end.isError ? (
        <Text style={[s.error, { color: theme.red }]}>{t(errorKey(codeOf(end.error)))}</Text>
      ) : null}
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
        <Button
          kind="danger"
          icon="stop-circle-outline"
          label="crew.end"
          onPress={() => setConfirm(true)}
        />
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
  const theme = useTheme();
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
        <Button
          label="crew.scanQR"
          icon="qr-code-outline"
          kind="soft"
          onPress={() => setScan(true)}
        />
        {mark.isSuccess && !who ? <Line tone="green">{t(RESULT[mark.data.result])}</Line> : null}
        {mark.isError && !who ? (
          <Text style={[s.error, { color: theme.red }]}>{t(errorKey(codeOf(mark.error)))}</Text>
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
        <View style={[st.shade, { backgroundColor: theme.overlay }]}>
          <View
            style={[
              s.card,
              st.sheet,
              { backgroundColor: theme.surface, borderColor: theme.border },
            ]}
          >
            <H>{who ? tf("crew.markTitle", { name: who.student.first_name }) : ""}</H>
            <Text style={[s.label, { color: theme.sub }]}>{t("crew.markWhy")}</Text>
            <Chips
              options={(["card_forgotten", "reader_fault"] as const).map((r) => ({
                value: r,
                label: t(`crew.reason.${r}`),
              }))}
              value={reason}
              onChange={setReason}
            />
            {mark.isError ? (
              <Text style={[s.error, { color: theme.red }]}>{t(errorKey(codeOf(mark.error)))}</Text>
            ) : null}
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

const PLACE_TONE: Record<Place, Tone> = {
  on: "green",
  off: "blue",
  absent: "amber",
  waiting: "neutral",
};

function Stops({ trip, onPick }: { trip: CrewTrip; onPick?: (s: CrewStudent) => void }) {
  return (
    <>
      {(trip.stops ?? []).map((stopItem) => (
        <Card key={stopItem.id}>
          <View style={s.row}>
            <View style={s.grow}>
              <H>
                {stopItem.seq}. {stopItem.name}
              </H>
            </View>
            <Line tone="sub" time>
              {plannedAt(trip.planned_start, stopItem.planned_offset_s)}
            </Line>
          </View>
          {(stopItem.students ?? []).map((k) => (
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
  const theme = useTheme();
  const kind = useInstitutionKind();
  const place = placeOf(student);
  const body = (
    <View style={[st.kid, { borderTopColor: theme.border }]}>
      <View style={s.grow}>
        <Text style={[st.studentName, { color: theme.ink }]}>
          {student.first_name} · {tk("inst.classLabel", kind)}: {student.class_name}
          {student.section ? ` ${student.section}` : ""}
        </Text>
        {student.special_needs_note ? (
          <View style={[st.noteCallout, { backgroundColor: theme.amberSoft }]}>
            <Ionicons name="alert-circle-outline" size={14} color={theme.amber} />
            <Text style={[st.noteText, { color: theme.amber }]}>{student.special_needs_note}</Text>
          </View>
        ) : null}
      </View>
      <StatusPill label={t(`crew.place.${place}`)} tone={PLACE_TONE[place]} />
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
  checkList: { marginTop: 4 },
  checkRow: {
    flexDirection: "row",
    alignItems: "center",
    gap: 10,
    paddingVertical: 8,
  },
  checkLabel: { flex: 1, fontSize: 14, ...bold("600") },
  checkSeg: { width: 156 },
  shade: { flex: 1, justifyContent: "center", padding: 16 },
  sheet: { gap: 10 },
  kid: {
    flexDirection: "row",
    alignItems: "center",
    gap: 10,
    minHeight: 52,
    borderTopWidth: 1,
    paddingVertical: 8,
  },
  studentName: { fontSize: 15, ...bold("600") },
  noteCallout: {
    flexDirection: "row",
    alignItems: "center",
    gap: 5,
    paddingHorizontal: 8,
    paddingVertical: 4,
    borderRadius: 8,
    marginTop: 4,
    alignSelf: "flex-start",
  },
  noteText: { fontSize: 12, ...bold("600"), flexShrink: 1 },
});
