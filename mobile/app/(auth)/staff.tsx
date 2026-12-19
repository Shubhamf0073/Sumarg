import { useRouter } from "expo-router";
import { useState } from "react";
import {
  ActivityIndicator,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  TextInput,
  View,
} from "react-native";
import {
  MOBILE_RE,
  normalise,
  PIN_RE,
  SCHOOL_CODE_RE,
  SignInError,
  useStaffSignIn,
} from "../../src/api/auth";
import { t } from "../../src/i18n";
import { ui } from "../../src/ui/form";
import { Text } from "../../src/ui/text";

/** Driver/attendant sign-in: school code, mobile and PIN. On success the root layout moves to the driver tabs, or to
 * the change-PIN screen while the PIN is the one the school set. */
export default function StaffSignIn() {
  const router = useRouter();
  const [school, setSchool] = useState("");
  const [mobile, setMobile] = useState("");
  const [pin, setPin] = useState("");
  const signIn = useStaffSignIn();
  const input = normalise({ school_code: school, mobile });
  const valid =
    SCHOOL_CODE_RE.test(input.school_code) && MOBILE_RE.test(input.mobile) && PIN_RE.test(pin);

  const submit = () => {
    if (!valid || signIn.isPending) return;
    signIn.mutate({ ...input, pin }, { onError: () => setPin("") });
  };
  const err = signIn.error instanceof SignInError ? signIn.error.key : null;

  return (
    <KeyboardAvoidingView
      style={ui.screen}
      behavior={Platform.OS === "ios" ? "padding" : undefined}
    >
      <View style={ui.card}>
        <Text style={ui.title}>{t("auth.title")}</Text>
        <Text style={ui.sub}>{t("auth.staffSubtitle")}</Text>

        <Text style={ui.label}>{t("auth.schoolCode")}</Text>
        <TextInput
          style={ui.input}
          value={school}
          onChangeText={setSchool}
          autoCapitalize="none"
          autoCorrect={false}
          placeholder={t("auth.schoolCodeHint")}
          placeholderTextColor="#94a3b8"
          maxLength={30}
          accessibilityLabel={t("auth.schoolCode")}
        />

        <Text style={ui.label}>{t("auth.mobile")}</Text>
        <View style={ui.row}>
          <Text style={ui.prefix}>+91</Text>
          <TextInput
            style={[ui.input, ui.grow]}
            value={mobile}
            onChangeText={setMobile}
            keyboardType="phone-pad"
            textContentType="telephoneNumber"
            autoComplete="tel"
            placeholder="98765 43210"
            placeholderTextColor="#94a3b8"
            maxLength={14}
            accessibilityLabel={t("auth.mobile")}
          />
        </View>

        <Text style={ui.label}>{t("auth.pin")}</Text>
        <TextInput
          style={[ui.input, ui.code]}
          value={pin}
          onChangeText={(v) => setPin(v.replace(/\D/g, "").slice(0, 6))}
          keyboardType="number-pad"
          secureTextEntry
          autoComplete="off"
          maxLength={6}
          accessibilityLabel={t("auth.pin")}
          onSubmitEditing={submit}
        />

        {err && <Text style={ui.error}>{t(err)}</Text>}

        <Pressable
          style={[ui.button, (!valid || signIn.isPending) && ui.buttonOff]}
          onPress={submit}
          disabled={!valid || signIn.isPending}
          accessibilityRole="button"
        >
          {signIn.isPending ? (
            <ActivityIndicator color="#fff" />
          ) : (
            <Text style={ui.buttonText}>{t("auth.signIn")}</Text>
          )}
        </Pressable>

        <Pressable
          style={ui.link}
          onPress={() => router.replace("/(auth)/login")}
          accessibilityRole="button"
        >
          <Text style={ui.linkText}>{t("auth.parentLink")}</Text>
        </Pressable>
      </View>
    </KeyboardAvoidingView>
  );
}
