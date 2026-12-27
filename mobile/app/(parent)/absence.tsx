import Ionicons from "@expo/vector-icons/Ionicons";
import { router, useLocalSearchParams } from "expo-router";
import { useState } from "react";
import { ScrollView, StyleSheet, TextInput, View } from "react-native";
import { type AbsenceFields, ApiError, useHome, useMarkAbsent } from "../../src/api/parent";
import { useInstitutionKind } from "../../src/features";
import { t, tk } from "../../src/i18n";
import { absenceDates, errorKey } from "../../src/parent/format";
import { Avatar, Button, Card, Chips, H, Line, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

type Direction = AbsenceFields["direction"];

/** Mark a child absent: today (before the cutoff, the server decides) up to 30 days ahead, one or both trips. */
export default function Absence() {
  const theme = useTheme();
  const kind = useInstitutionKind();
  const studentId = Number(useLocalSearchParams<{ student_id: string }>().student_id) || 0;
  const home = useHome();
  const child = home.data?.children?.find((c) => c.id === studentId);
  const today = home.data?.today;
  const mark = useMarkAbsent();

  const [date, setDate] = useState<string | null>(null);
  const [direction, setDirection] = useState<Direction>("both");
  const [reason, setReason] = useState("");
  const [showAll, setShowAll] = useState(false);

  const dates = today ? absenceDates(today) : [];
  const shown = showAll ? dates : dates.slice(0, 7);
  const chosen = date ?? dates[0] ?? null;
  const code = mark.error instanceof ApiError ? mark.error.code : undefined;

  const submit = () => {
    if (!chosen || !studentId) return;
    mark.mutate(
      {
        student_id: studentId,
        date: chosen,
        direction,
        ...(reason.trim() ? { reason: reason.trim() } : {}),
      },
      { onSuccess: () => router.back() },
    );
  };

  return (
    <ScrollView
      style={[s.page, { backgroundColor: theme.bg }]}
      contentContainerStyle={s.pageBody}
      keyboardShouldPersistTaps="handled"
    >
      {child ? (
        <Card accent="primary">
          <View style={s.row}>
            <Avatar name={child.name} size={42} />
            <View style={s.grow}>
              <H>{child.name}</H>
              <Text style={{ color: theme.sub, fontSize: 13 }}>
                {`${tk("inst.classLabel", kind)}: ${child.class_name} ${child.section}`.trim()}
              </Text>
            </View>
          </View>
        </Card>
      ) : null}

      <Card>
        <Text style={[s.label, { color: theme.sub }]}>{t("absence.date")}</Text>
        <Chips
          options={shown.map((d, i) => ({
            value: d,
            label: i === 0 ? t("absence.today") : d.slice(5),
          }))}
          value={chosen}
          onChange={setDate}
        />
        {!showAll && dates.length > 7 ? (
          <Button
            compact
            kind="outline"
            icon="calendar-outline"
            label="absence.moreDates"
            onPress={() => setShowAll(true)}
          />
        ) : null}

        <Text style={[s.label, { color: theme.sub }]}>{t("absence.which")}</Text>
        <Chips
          options={(["both", "to_school", "from_school"] as const).map((d) => ({
            value: d,
            label: tk(`dir.${d}`, kind),
          }))}
          value={direction}
          onChange={setDirection}
        />

        <View
          style={[styles.hintBox, { backgroundColor: theme.amberSoft, borderColor: theme.border }]}
        >
          <Ionicons name="time-outline" size={16} color={theme.amber} />
          <View style={s.grow}>
            <Line tone="amber">{t("absence.cutoffHint")}</Line>
          </View>
        </View>

        <Text style={[s.label, { color: theme.sub }]}>{t("absence.reason")}</Text>
        <TextInput
          style={[
            s.input,
            {
              backgroundColor: theme.surfaceSubtle,
              borderColor: theme.border,
              color: theme.ink,
            },
          ]}
          value={reason}
          onChangeText={setReason}
          maxLength={200}
          placeholder={t("absence.reasonHint")}
          placeholderTextColor={theme.placeholder}
        />
        {mark.isError ? (
          <Text style={[s.error, { color: theme.red }]}>{t(errorKey(code))}</Text>
        ) : null}
        <Button
          icon="checkmark-circle-outline"
          label="absence.submit"
          busy={mark.isPending}
          disabled={!chosen || !studentId}
          onPress={submit}
        />
      </Card>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  hintBox: {
    flexDirection: "row",
    alignItems: "flex-start",
    gap: 8,
    padding: 12,
    borderRadius: 12,
    borderWidth: 1,
    marginTop: 4,
  },
});
