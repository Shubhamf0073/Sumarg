import { useState } from "react";
import { Modal, Pressable, StyleSheet, View } from "react-native";
import { useSOS } from "../api/crew";
import { ApiError } from "../api/parent";
import { useFeatures } from "../features";
import { t, tf } from "../i18n";
import { errorKey, istTime } from "../parent/format";
import { bold } from "../ui/font";
import { Button, Card, s } from "../ui/kit";
import { Text } from "../ui/text";
import { useTheme } from "../ui/theme";
import { newKey } from "./logic";
import { phonePosition } from "./position";

/**
 * The crew's SOS: one big button, then a confirm (no accidental alarms). One Idempotency-Key per confirm screen, so a
 * retry after a network failure raises the same alert, not a second one.
 */
export function SosButton(props: { tripId?: number }) {
  // Phase 1 has no SOS (server switch, src/features.ts); the hooks below never mount. The card is drawn here, not by the screen, so
  // an SOS that is off leaves no empty card behind (M11.4).
  if (!useFeatures().sos) return null;
  return (
    <Card accent="red">
      <SosButtonOn {...props} />
    </Card>
  );
}

function SosButtonOn({ tripId }: { tripId?: number }) {
  const theme = useTheme();
  const sos = useSOS();
  const [key, setKey] = useState<string | null>(null);
  const code = sos.error instanceof ApiError ? sos.error.code : undefined;

  const send = async () => {
    if (!key) return;
    // Crew location only during a running trip (docs/07 §3); otherwise the server uses the bus's last fix.
    const pos = tripId ? await phonePosition(true) : undefined;
    sos.mutate(
      { key, body: { ...(tripId ? { trip_id: tripId } : {}), ...(pos ?? {}) } },
      { onSuccess: () => setKey(null) },
    );
  };

  return (
    <View style={st.box}>
      <View style={[st.halo, { backgroundColor: theme.redSoft }]}>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={t("sos.button")}
          onPress={() => {
            sos.reset();
            setKey(newKey());
          }}
          style={({ pressed }) => [
            st.sos,
            { backgroundColor: theme.dangerBg },
            pressed && s.pressed,
          ]}
        >
          <Text style={[st.sosText, { color: theme.dangerOnFill }]}>{t("sos.button")}</Text>
        </Pressable>
      </View>
      <Text style={[st.hint, { color: sos.isSuccess ? theme.green : theme.sub }]}>
        {sos.isSuccess ? tf("sos.sent", { time: istTime(sos.data.at) }) : t("sos.hint")}
      </Text>
      <Modal
        visible={key !== null}
        transparent
        animationType="fade"
        onRequestClose={() => setKey(null)}
      >
        <View style={[st.shade, { backgroundColor: theme.overlay }]}>
          <View
            style={[
              s.card,
              st.sheet,
              { backgroundColor: theme.surface, borderColor: theme.border },
            ]}
          >
            <Text style={[s.h, { color: theme.ink }]}>{t("sos.confirm")}</Text>
            {sos.isError ? (
              <Text style={[s.error, { color: theme.red }]}>{t(errorKey(code))}</Text>
            ) : null}
            <Button
              kind="danger"
              label="sos.send"
              busy={sos.isPending}
              onPress={() => void send()}
            />
            <Button
              kind="soft"
              label="crew.cancel"
              disabled={sos.isPending}
              onPress={() => setKey(null)}
            />
          </View>
        </View>
      </Modal>
    </View>
  );
}

const st = StyleSheet.create({
  box: { alignItems: "center", gap: 10, paddingVertical: 6 },
  halo: {
    width: 142,
    height: 142,
    borderRadius: 71,
    alignItems: "center",
    justifyContent: "center",
  },
  sos: {
    width: 116,
    height: 116,
    borderRadius: 58,
    alignItems: "center",
    justifyContent: "center",
  },
  sosText: { fontSize: 30, ...bold("800"), letterSpacing: 1 },
  hint: { fontSize: 14, textAlign: "center", lineHeight: 20 },
  shade: { flex: 1, justifyContent: "center", padding: 16 },
  sheet: { gap: 12 },
});
