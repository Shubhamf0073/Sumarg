import Ionicons from "@expo/vector-icons/Ionicons";
import { useLocalSearchParams } from "expo-router";
import { useState } from "react";
import { StyleSheet, TextInput, View } from "react-native";
import { ApiError } from "../../src/api/parent";
import {
  type AlertView,
  type InboxAlert,
  useAcknowledge,
  useAlerts,
  useResolve,
} from "../../src/api/staff";
import { t, useLang } from "../../src/i18n";
import { errorKey, istDate, istTime } from "../../src/parent/format";
import { useScreenActive } from "../../src/parent/useScreenActive";
import { alertParam, kindKey, severityTone, where } from "../../src/staff/format";
import { Button, Card, Empty, H, Line, Page, Segmented, StatusPill, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { type Tone, useTheme } from "../../src/ui/theme";

/**
 * Alerts inbox for the school office (M8R.27, docs/02 A36): open and acknowledged alerts of my scope, newest first,
 * or the resolved ones. Acknowledge, or resolve with a note. A tapped push opens it with that alert picked out
 * (`?alert=<id>`). Refreshes every 30 s while in front; pushes announce new alerts in between.
 */
export default function StaffAlerts() {
  useLang();
  const picked = alertParam(useLocalSearchParams<{ alert?: string }>().alert);
  const [view, setView] = useState<AlertView>("active");
  const active = useScreenActive();
  const q = useAlerts(view, active);
  const items = q.data ?? [];

  return (
    <Page q={q} hasData={Boolean(q.data)}>
      <Segmented
        options={[
          { value: "active", label: t("alerts.active") },
          { value: "resolved", label: t("alerts.resolved") },
        ]}
        value={view}
        onChange={setView}
      />
      {items.length === 0 ? (
        <Empty
          text={view === "active" ? "alerts.emptyActive" : "alerts.emptyResolved"}
          icon={view === "active" ? "checkmark-circle-outline" : "archive-outline"}
        />
      ) : (
        items.map((a) => <AlertCard key={a.id} a={a} picked={a.id === picked} />)
      )}
    </Page>
  );
}

function AlertCard({ a, picked }: { a: InboxAlert; picked: boolean }) {
  const theme = useTheme();
  const ack = useAcknowledge();
  const resolve = useResolve();
  const [resolving, setResolving] = useState(false);
  const [note, setNote] = useState("");
  const failed = ack.error ?? resolve.error;
  const code = failed instanceof ApiError ? failed.code : undefined;
  const place = where(a);
  const trimmed = note.trim();
  const sevTone: Tone = severityTone(a.severity) === "sub" ? "neutral" : severityTone(a.severity);

  return (
    <Card accent={sevTone} highlight={picked}>
      <View style={s.row}>
        <View style={s.grow}>
          <H>{t(kindKey(a.kind))}</H>
        </View>
        <Line time tone="sub">
          {istDate(a.at)} {istTime(a.at)}
        </Line>
      </View>

      <View style={st.pillRow}>
        <StatusPill
          label={t(`alerts.severity.${a.severity}`)}
          tone={sevTone}
          icon={
            a.severity === "critical"
              ? "alert-circle-outline"
              : a.severity === "high"
                ? "warning-outline"
                : "information-circle-outline"
          }
        />
        <StatusPill
          label={t(`alerts.status.${a.status}`)}
          tone={
            a.status === "resolved" ? "green" : a.status === "acknowledged" ? "blue" : "neutral"
          }
        />
      </View>

      {place ? (
        <View style={s.row}>
          <Ionicons name="bus-outline" size={15} color={theme.muted} />
          <Line>{place}</Line>
        </View>
      ) : null}
      {(a.students?.length ?? 0) > 0 || a.student ? (
        <View style={s.row}>
          <Ionicons name="person-outline" size={15} color={theme.muted} />
          <Line>
            {a.students && a.students.length > 0
              ? a.students
                  .filter((x): x is NonNullable<typeof x> => x != null)
                  .map((x) => x.label)
                  .join(", ")
              : a.student?.label}
          </Line>
        </View>
      ) : null}
      {a.acknowledged_by ? (
        <Line tone="sub">
          {t("alerts.ackBy")} {a.acknowledged_by}
        </Line>
      ) : null}
      {a.resolution ? (
        <View
          style={[st.resolutionBox, { backgroundColor: theme.greenSoft, borderColor: theme.green }]}
        >
          <Ionicons name="checkmark-done-outline" size={16} color={theme.green} />
          <View style={s.grow}>
            <Line tone="green">
              {a.resolved_by
                ? `${t("alerts.resolvedBy")} ${a.resolved_by}: ${a.resolution}`
                : a.resolution === "Read on another bus"
                  ? t("alerts.autoResolvedOtherBus")
                  : a.resolution}
            </Line>
          </View>
        </View>
      ) : null}

      {a.status !== "resolved" && !resolving ? (
        <View style={st.actions}>
          {a.status === "open" ? (
            <View style={s.grow}>
              <Button
                compact
                label="alerts.acknowledge"
                busy={ack.isPending}
                onPress={() => ack.mutate(a.id)}
              />
            </View>
          ) : null}
          <View style={s.grow}>
            <Button compact kind="soft" label="alerts.resolve" onPress={() => setResolving(true)} />
          </View>
        </View>
      ) : null}

      {a.status !== "resolved" && resolving ? (
        <View style={{ gap: 8 }}>
          <TextInput
            style={[
              s.input,
              st.noteInput,
              {
                backgroundColor: theme.surfaceSubtle,
                borderColor: theme.border,
                color: theme.ink,
              },
            ]}
            value={note}
            onChangeText={setNote}
            placeholder={t("alerts.resolutionHint")}
            placeholderTextColor={theme.placeholder}
            maxLength={500}
            multiline
            accessibilityLabel={t("alerts.resolution")}
          />
          <View style={st.actions}>
            <View style={s.grow}>
              <Button
                compact
                label="alerts.resolveSave"
                busy={resolve.isPending}
                disabled={trimmed === ""}
                onPress={() => resolve.mutate({ id: a.id, resolution: trimmed })}
              />
            </View>
            <View style={s.grow}>
              <Button
                compact
                kind="outline"
                label="common.cancel"
                onPress={() => setResolving(false)}
              />
            </View>
          </View>
        </View>
      ) : null}

      {failed ? <Text style={[s.error, { color: theme.red }]}>{t(errorKey(code))}</Text> : null}
    </Card>
  );
}

const st = StyleSheet.create({
  pillRow: { flexDirection: "row", flexWrap: "wrap", gap: 6 },
  actions: { flexDirection: "row", gap: 8, marginTop: 4 },
  noteInput: { minHeight: 80, textAlignVertical: "top" },
  resolutionBox: {
    flexDirection: "row",
    alignItems: "flex-start",
    gap: 8,
    padding: 10,
    borderRadius: 10,
    borderLeftWidth: 3,
  },
});
