import { useState } from "react";
import { ActivityIndicator, Pressable, TextInput, View } from "react-native";
import { PIN_RE, SignInError, useChangePin } from "../../src/api/auth";
import { t } from "../../src/i18n";
import { useSignOut } from "../../src/session/signOut";
import { AuthShell, useFormStyles } from "../../src/ui/form";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

const digits = (v: string) => v.replace(/\D/g, "").slice(0, 6);

/** Forced while the PIN is the one the school set: current PIN + a new one twice. On success the root layout moves to
 * the driver tabs; this session stays, any other ends. */
export default function ChangePin() {
  const theme = useTheme();
  const f = useFormStyles(theme);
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
      <Text style={f.label}>{label}</Text>
      <TextInput
        style={[f.input, f.code]}
        value={value}
        onChangeText={(v) => set(digits(v))}
        keyboardType="number-pad"
        secureTextEntry
        autoComplete="off"
        maxLength={6}
        placeholder="••••••"
        placeholderTextColor={theme.placeholder}
        accessibilityLabel={label}
        onSubmitEditing={done}
      />
    </>
  );

  return (
    <AuthShell roleLabel={t("auth.role.pin")}>
      <Text style={f.title}>{t("pin.title")}</Text>
      <Text style={f.sub}>{t("pin.sub")}</Text>

      {field(t("pin.current"), current, setCurrent)}
      {field(t("pin.new"), next, setNext)}
      {field(t("pin.confirm"), confirm, setConfirm, submit)}

      {mismatch && <Text style={f.error}>{t("pin.mismatch")}</Text>}
      {err && <Text style={f.error}>{t(err)}</Text>}

      <Pressable
        style={({ pressed }) => [
          f.button,
          (!valid || change.isPending) && f.buttonOff,
          pressed && valid && !change.isPending && { opacity: 0.86 },
        ]}
        onPress={submit}
        disabled={!valid || change.isPending}
        accessibilityRole="button"
      >
        {change.isPending ? (
          <ActivityIndicator color={theme.primaryOnFill} />
        ) : (
          <Text style={f.buttonText}>{t("pin.save")}</Text>
        )}
      </Pressable>

      <View style={f.divider} />

      <Pressable
        style={f.linkCenter}
        onPress={signOut}
        disabled={leaving}
        accessibilityRole="button"
      >
        <Text style={[f.linkText, leaving && f.linkOff]}>{t("pin.signOut")}</Text>
      </Pressable>
    </AuthShell>
  );
}
