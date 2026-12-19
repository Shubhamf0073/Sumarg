import { router, useLocalSearchParams } from "expo-router";
import { useState } from "react";
import { ScrollView, TextInput } from "react-native";
import { type AbsenceFields, ApiError, useHome, useMarkAbsent } from "../../src/api/parent";
import { t } from "../../src/i18n";
import { absenceDates, errorKey } from "../../src/parent/format";
import { Button, Card, Chips, Line, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

type Direction = AbsenceFields["direction"];

/** Mark a child absent: today (before the cutoff, the server decides) up to 30 days ahead, one or both trips. */
export default function Absence() {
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
      style={s.page}
      contentContainerStyle={s.pageBody}
      keyboardShouldPersistTaps="handled"
    >
      <Card>
        {child ? <Line>{child.name}</Line> : null}
        <Text style={s.label}>{t("absence.date")}</Text>
        <Chips
          options={shown.map((d, i) => ({
            value: d,
            label: i === 0 ? t("absence.today") : d.slice(5),
          }))}
          value={chosen}
          onChange={setDate}
        />
        {!showAll && dates.length > 7 ? (
          <Button kind="soft" label="absence.moreDates" onPress={() => setShowAll(true)} />
        ) : null}
        <Text style={s.label}>{t("absence.which")}</Text>
        <Chips
          options={(["both", "to_school", "from_school"] as const).map((d) => ({
            value: d,
            label: t(`dir.${d}`),
          }))}
          value={direction}
          onChange={setDirection}
        />
        <Line tone="sub">{t("absence.cutoffHint")}</Line>
        <Text style={s.label}>{t("absence.reason")}</Text>
        <TextInput
          style={s.input}
          value={reason}
          onChangeText={setReason}
          maxLength={200}
          placeholder={t("absence.reasonHint")}
          placeholderTextColor="#94a3b8"
        />
        {mark.isError ? <Text style={s.error}>{t(errorKey(code))}</Text> : null}
        <Button
          label="absence.submit"
          busy={mark.isPending}
          disabled={!chosen || !studentId}
          onPress={submit}
        />
      </Card>
    </ScrollView>
  );
}
