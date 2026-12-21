import { useLocalSearchParams } from "expo-router";
import { useState } from "react";
import { TextInput, View } from "react-native";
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
import { Button, C, Card, Chips, Empty, H, Line, Page, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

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
      <Chips
        options={[
          { value: "active", label: t("alerts.active") },
          { value: "resolved", label: t("alerts.resolved") },
        ]}
        value={view}
        onChange={setView}
      />
      {items.length === 0 ? (
        <Empty text={view === "active" ? "alerts.emptyActive" : "alerts.emptyResolved"} />
      ) : (
        items.map((a) => <AlertCard key={a.id} a={a} picked={a.id === picked} />)
      )}
    </Page>
  );
}

function AlertCard({ a, picked }: { a: InboxAlert; picked: boolean }) {
  const ack = useAcknowledge();
  const resolve = useResolve();
  const [resolving, setResolving] = useState(false);
  const [note, setNote] = useState("");
  const failed = ack.error ?? resolve.error;
  const code = failed instanceof ApiError ? failed.code : undefined;
  const place = where(a);
  const trimmed = note.trim();

  return (
    <View style={picked ? { borderRadius: 16, borderWidth: 2, borderColor: C.blue } : null}>
      <Card>
        <View style={s.row}>
          <View style={s.grow}>
            <H>{t(kindKey(a.kind))}</H>
          </View>
          <Line time tone="sub">
            {istDate(a.at)} {istTime(a.at)}
          </Line>
        </View>
        <Line tone={severityTone(a.severity)}>
          {t(`alerts.severity.${a.severity}`)} · {t(`alerts.status.${a.status}`)}
        </Line>
        {place ? <Line>{place}</Line> : null}
        {a.student ? <Line>{a.student.label}</Line> : null}
        {a.acknowledged_by ? (
          <Line tone="sub">
            {t("alerts.ackBy")} {a.acknowledged_by}
          </Line>
        ) : null}
        {a.resolution ? (
          <Line tone="sub">
            {t("alerts.resolvedBy")} {a.resolved_by}: {a.resolution}
          </Line>
        ) : null}

        {a.status === "open" ? (
          <Button
            label="alerts.acknowledge"
            busy={ack.isPending}
            onPress={() => ack.mutate(a.id)}
          />
        ) : null}
        {a.status !== "resolved" && !resolving ? (
          <Button kind="soft" label="alerts.resolve" onPress={() => setResolving(true)} />
        ) : null}
        {a.status !== "resolved" && resolving ? (
          <>
            <TextInput
              style={s.input}
              value={note}
              onChangeText={setNote}
              placeholder={t("alerts.resolutionHint")}
              placeholderTextColor="#94a3b8"
              maxLength={500}
              multiline
              accessibilityLabel={t("alerts.resolution")}
            />
            <Button
              label="alerts.resolveSave"
              busy={resolve.isPending}
              disabled={trimmed === ""}
              onPress={() => resolve.mutate({ id: a.id, resolution: trimmed })}
            />
            <Button kind="soft" label="common.cancel" onPress={() => setResolving(false)} />
          </>
        ) : null}
        {failed ? <Text style={s.error}>{t(errorKey(code))}</Text> : null}
      </Card>
    </View>
  );
}
