import Ionicons from "@expo/vector-icons/Ionicons";
import { useState } from "react";
import { Image, Pressable, ScrollView, StyleSheet, TextInput, View } from "react-native";
import { useReportIncident, useToday } from "../../src/api/crew";
import { ApiError } from "../../src/api/parent";
import { CameraSheet } from "../../src/driver/CameraSheet";
import { newKey, pickTrip } from "../../src/driver/logic";
import { t, tf } from "../../src/i18n";
import { errorKey } from "../../src/parent/format";
import { Button, Card, Chips, H, Line, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

const KINDS = [
  "breakdown",
  "accident",
  "medical",
  "student_issue",
  "traffic",
  "harassment",
  "other",
] as const;
type Kind = (typeof KINDS)[number];
const MAX = 4;

/**
 * Report an incident on my current trip (the server picks it as for SOS) with up to 4 small photos. One key per
 * draft: a retry after a network failure is the same report; "Report another" starts a new draft.
 */
export default function Incidents() {
  const theme = useTheme();
  const today = useToday();
  const trip = pickTrip(today.data?.trips ?? []);
  const report = useReportIncident();
  const [key, setKey] = useState(newKey);
  const [kind, setKind] = useState<Kind | null>(null);
  const [text, setText] = useState("");
  const [photos, setPhotos] = useState<string[]>([]);
  const [camera, setCamera] = useState(false);
  const code = report.error instanceof ApiError ? report.error.code : undefined;

  const reset = () => {
    report.reset();
    setKey(newKey());
    setKind(null);
    setText("");
    setPhotos([]);
  };

  if (report.isSuccess) {
    return (
      <ScrollView
        style={[s.page, { backgroundColor: theme.bg }]}
        contentContainerStyle={s.pageBody}
      >
        <Card accent="green">
          <View style={st.confirmWrap}>
            <View style={[st.confirmIcon, { backgroundColor: theme.greenSoft }]}>
              <Ionicons name="checkmark-circle" size={32} color={theme.green} />
            </View>
            <Line tone="green">{t("incident.sent")}</Line>
            <Button label="incident.another" kind="soft" onPress={reset} />
          </View>
        </Card>
      </ScrollView>
    );
  }

  const submit = () => {
    if (!kind || !text.trim()) return;
    report.mutate({
      key,
      draft: {
        kind,
        description: text.trim(),
        tripId:
          trip && (trip.status === "started" || trip.status === "scheduled") ? trip.id : undefined,
        photos,
      },
    });
  };

  return (
    <ScrollView
      style={[s.page, { backgroundColor: theme.bg }]}
      contentContainerStyle={s.pageBody}
      keyboardShouldPersistTaps="handled"
    >
      <Card>
        <H>{t("incident.title")}</H>
        {trip ? (
          <Line tone="sub">
            {trip.route.code} · {trip.bus}
          </Line>
        ) : null}
        <Text style={[s.label, { color: theme.sub }]}>{t("incident.kind")}</Text>
        <Chips
          options={KINDS.map((k) => ({ value: k, label: t(`incident.kind.${k}`) }))}
          value={kind}
          onChange={setKind}
        />
        <Text style={[s.label, { color: theme.sub }]}>{t("incident.description")}</Text>
        <TextInput
          style={[
            s.input,
            st.text,
            {
              backgroundColor: theme.surfaceSubtle,
              borderColor: theme.border,
              color: theme.ink,
            },
          ]}
          value={text}
          onChangeText={setText}
          maxLength={1000}
          multiline
          placeholder={t("incident.descriptionHint")}
          placeholderTextColor={theme.placeholder}
        />
        <Text style={[s.label, { color: theme.sub }]}>
          {tf("incident.photos", { n: photos.length })}
        </Text>
        <View style={st.thumbs}>
          {photos.map((uri) => (
            <View key={uri} style={st.thumbWrap}>
              <Image
                source={{ uri }}
                style={[st.thumb, { backgroundColor: theme.surfaceSubtle }]}
              />
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={t("incident.removePhoto")}
                onPress={() => setPhotos((p) => p.filter((x) => x !== uri))}
                style={({ pressed }) => [st.removeBadge, pressed && s.pressed]}
              >
                <Ionicons name="close-circle" size={24} color={theme.red} />
              </Pressable>
            </View>
          ))}
        </View>
        {photos.length < MAX ? (
          <Button
            kind="soft"
            icon="camera-outline"
            label="incident.addPhoto"
            onPress={() => setCamera(true)}
          />
        ) : null}
        {report.isError ? (
          <Text style={[s.error, { color: theme.red }]}>{t(errorKey(code))}</Text>
        ) : null}
        <Button
          icon="send-outline"
          label="incident.submit"
          busy={report.isPending}
          disabled={!kind || !text.trim()}
          onPress={submit}
        />
      </Card>
      <CameraSheet
        mode="photo"
        visible={camera}
        onClose={() => setCamera(false)}
        onPhoto={(uri) => {
          setCamera(false);
          setPhotos((p) => (p.length < MAX ? [...p, uri] : p));
        }}
      />
    </ScrollView>
  );
}

const st = StyleSheet.create({
  confirmWrap: { alignItems: "center", gap: 12, paddingVertical: 12 },
  confirmIcon: {
    width: 60,
    height: 60,
    borderRadius: 30,
    alignItems: "center",
    justifyContent: "center",
  },
  text: { minHeight: 96, textAlignVertical: "top" },
  thumbs: { flexDirection: "row", flexWrap: "wrap", gap: 10 },
  thumbWrap: { position: "relative" },
  thumb: { width: 78, height: 78, borderRadius: 12 },
  removeBadge: {
    position: "absolute",
    top: -8,
    right: -8,
    width: 32,
    height: 32,
    alignItems: "center",
    justifyContent: "center",
  },
});
