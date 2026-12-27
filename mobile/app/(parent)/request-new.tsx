import { router } from "expo-router";
import { useState } from "react";
import { ActivityIndicator, ScrollView, TextInput, View } from "react-native";
import {
  ApiError,
  type RequestFields,
  useChildStops,
  useHome,
  useSendRequest,
} from "../../src/api/parent";
import { useInstitutionKind } from "../../src/features";
import { instKey, t, tk } from "../../src/i18n";
import { errorKey } from "../../src/parent/format";
import { requestDetails } from "../../src/parent/request";
import { Button, Card, Chips, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

type Kind = RequestFields["kind"];
type Relation = NonNullable<RequestFields["details"]["relation"]>;
const KINDS: readonly Kind[] = ["stop_change", "pickup_person", "contact", "other"];
const RELATIONS: readonly Relation[] = [
  "mother",
  "father",
  "guardian",
  "grandparent",
  "sibling",
  "other",
];

/** New request to the school: one open per child per kind (the server says if one is already open). */
export default function RequestNew() {
  const theme = useTheme();
  const instKind = useInstitutionKind();
  const home = useHome();
  const children = home.data?.children ?? [];
  const send = useSendRequest();

  const [studentId, setStudentId] = useState<number | null>(null);
  const [kind, setKind] = useState<Kind>("stop_change");
  const [direction, setDirection] = useState<"to_school" | "from_school">("to_school");
  const [name, setName] = useState("");
  const [mobile, setMobile] = useState("");
  const [relation, setRelation] = useState<Relation | null>(null);
  const [note, setNote] = useState("");
  const [stopId, setStopId] = useState<number | null>(null);

  const child = studentId ?? children[0]?.id ?? null;
  const stops = useChildStops(child, kind === "stop_change");
  const routes = (stops.data?.items ?? []).filter((r) => r.direction === direction);
  const details = requestDetails(kind, { direction, name, mobile, relation, note, stopId });
  const code = send.error instanceof ApiError ? send.error.code : undefined;

  const inputStyle = [
    s.input,
    {
      backgroundColor: theme.surfaceSubtle,
      borderColor: theme.border,
      color: theme.ink,
    },
  ];

  const submit = () => {
    if (!child || !details) return;
    send.mutate({ student_id: child, kind, details }, { onSuccess: () => router.back() });
  };

  return (
    <ScrollView
      style={[s.page, { backgroundColor: theme.bg }]}
      contentContainerStyle={s.pageBody}
      keyboardShouldPersistTaps="handled"
    >
      <Card>
        {children.length > 1 ? (
          <>
            <Text style={[s.label, { color: theme.sub }]}>{tk("requests.child", instKind)}</Text>
            <Chips
              options={children.map((c) => ({ value: String(c.id), label: c.name }))}
              value={child ? String(child) : null}
              onChange={(v) => {
                setStudentId(Number(v));
                setStopId(null); // another child: another campus's stops
              }}
            />
          </>
        ) : null}
        <Text style={[s.label, { color: theme.sub }]}>{t("requests.kind")}</Text>
        <Chips
          options={KINDS.map((k) => ({ value: k, label: t(`reqKind.${k}`) }))}
          value={kind}
          onChange={setKind}
        />

        {kind === "stop_change" ? (
          <>
            <Text style={[s.label, { color: theme.sub }]}>{t("absence.which")}</Text>
            <Chips
              options={(["to_school", "from_school"] as const).map((d) => ({
                value: d,
                label: tk(`dir.${d}`, instKind),
              }))}
              value={direction}
              onChange={(d) => {
                setDirection(d);
                setStopId(null);
              }}
            />
            <Text style={[s.label, { color: theme.sub }]}>{t("requests.stop")}</Text>
            {stops.isPending ? <ActivityIndicator color={theme.primaryInk} /> : null}
            {stops.isError ? (
              <Text style={[s.error, { color: theme.red }]}>{t("auth.err.network")}</Text>
            ) : null}
            {stops.data && routes.length === 0 ? (
              <Text style={{ color: theme.sub }}>{t("requests.noStops")}</Text>
            ) : null}
            {routes.map((r) => (
              <View key={r.route.id} style={{ gap: 6 }}>
                <Text style={{ color: theme.sub, fontSize: 13 }}>
                  {r.route.code} {r.route.name}
                </Text>
                <Chips
                  options={(r.stops ?? []).map((st) => ({ value: String(st.id), label: st.name }))}
                  value={stopId === null ? null : String(stopId)}
                  onChange={(v) => setStopId(stopId === Number(v) ? null : Number(v))}
                />
              </View>
            ))}
          </>
        ) : null}

        {kind === "pickup_person" ? (
          <>
            <Text style={[s.label, { color: theme.sub }]}>{t("requests.name")}</Text>
            <TextInput
              style={inputStyle}
              value={name}
              onChangeText={setName}
              maxLength={100}
              placeholderTextColor={theme.placeholder}
            />
            <Text style={[s.label, { color: theme.sub }]}>{t("requests.relation")}</Text>
            <Chips
              options={RELATIONS.map((r) => ({ value: r, label: t(`relation.${r}`) }))}
              value={relation}
              onChange={setRelation}
            />
          </>
        ) : null}

        {kind === "pickup_person" || kind === "contact" ? (
          <>
            <Text style={[s.label, { color: theme.sub }]}>{t("auth.mobile")}</Text>
            <TextInput
              style={inputStyle}
              value={mobile}
              onChangeText={setMobile}
              keyboardType="phone-pad"
              maxLength={13}
              placeholderTextColor={theme.placeholder}
            />
          </>
        ) : null}

        <Text style={[s.label, { color: theme.sub }]}>
          {t(
            kind === "stop_change"
              ? stopId === null
                ? "requests.stopNote"
                : "requests.noteOptional"
              : "requests.note",
          )}
        </Text>
        <TextInput
          style={[inputStyle, { minHeight: 96, textAlignVertical: "top" }]}
          value={note}
          onChangeText={setNote}
          maxLength={500}
          multiline
          placeholderTextColor={theme.placeholder}
        />
        {send.isError ? (
          <Text style={[s.error, { color: theme.red }]}>{t(errorKey(code))}</Text>
        ) : null}
        <Button
          icon="send-outline"
          label={instKey("requests.send", instKind)}
          busy={send.isPending}
          disabled={!child || !details}
          onPress={submit}
        />
      </Card>
    </ScrollView>
  );
}
