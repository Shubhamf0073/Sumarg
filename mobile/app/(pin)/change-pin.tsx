import { useState } from "react";
import {
  ActivityIndicator,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  TextInput,
  View,
} from "react-native";
import { PIN_RE, SignInError, useChangePin } from "../../src/api/auth";
import { t } from "../../src/i18n";
import { useSignOut } from "../../src/session/signOut";
import { ui } from "../../src/ui/form";
import { Text } from "../../src/ui/text";

const digits = (v: string) => v.replace(/\D/g, "").slice(0, 6);

/** Forced while the PIN is the one the school set: current PIN + a new one twice. On success the root layout moves to
 * the driver tabs; this session stays, any other ends. */
export default function ChangePin() {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const { signOut, leaving } = useSignOut();
  const change = useChangePin();
  const mismatch = confirm.length === 6 && confirm !== next;
  const valid = PIN_RE.test(current) && PIN_RE.test(next) && confirm === next;

  const submit = () => {
    if (!valid || change.isPending) return;
    change.mutate({ current_pin: current, new_pin: next }, { onError: () => setCurrent("") });
  };
  const err = change.error instanceof SignInError ? change.error.key : null;

  const field = (label: string, value: string, set: (v: string) => void, done?: () => void) => (
    <>
      <Text style={ui.label}>{label}</Text>
      <TextInput
        style={[ui.input, ui.code]}
        value={value}
        onChangeText={(v) => set(digits(v))}
        keyboardType="number-pad"
        secureTextEntry
        autoComplete="off"
        maxLength={6}
        accessibilityLabel={label}
        onSubmitEditing={done}
      />
    </>
  );

  return (
    <KeyboardAvoidingView
      style={ui.screen}
      behavior={Platform.OS === "ios" ? "padding" : undefined}
    >
      <View style={ui.card}>
        <Text style={ui.title}>{t("pin.title")}</Text>
        <Text style={ui.sub}>{t("pin.sub")}</Text>

        {field(t("pin.current"), current, setCurrent)}
        {field(t("pin.new"), next, setNext)}
        {field(t("pin.confirm"), confirm, setConfirm, submit)}

        {mismatch && <Text style={ui.error}>{t("pin.mismatch")}</Text>}
        {err && <Text style={ui.error}>{t(err)}</Text>}

        <Pressable
          style={[ui.button, (!valid || change.isPending) && ui.buttonOff]}
          onPress={submit}
          disabled={!valid || change.isPending}
          accessibilityRole="button"
        >
          {change.isPending ? (
            <ActivityIndicator color="#fff" />
          ) : (
            <Text style={ui.buttonText}>{t("pin.save")}</Text>
          )}
        </Pressable>

        <Pressable style={ui.link} onPress={signOut} disabled={leaving} accessibilityRole="button">
          <Text style={[ui.linkText, leaving && ui.linkOff]}>{t("pin.signOut")}</Text>
        </Pressable>
      </View>
    </KeyboardAvoidingView>
  );
}
