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
  SCHOOL_CODE_RE,
  SignInError,
  useOfficeSignIn,
} from "../../src/api/auth";
import { t } from "../../src/i18n";
import { ui } from "../../src/ui/form";
import { Text } from "../../src/ui/text";

/** School office sign-in (owner, admin, transport manager): school code, mobile and the portal password. On success
 * the root layout moves to the staff tabs (alerts inbox and pushes, M8R.27). */
export default function OfficeSignIn() {
  const router = useRouter();
  const [school, setSchool] = useState("");
  const [mobile, setMobile] = useState("");
  const [secret, setSecret] = useState("");
  const signIn = useOfficeSignIn();
  const input = normalise({ school_code: school, mobile });
  const valid =
    SCHOOL_CODE_RE.test(input.school_code) &&
    MOBILE_RE.test(input.mobile) &&
    secret.length > 0 &&
    secret.length <= 128;

  const submit = () => {
    if (!valid || signIn.isPending) return;
    signIn.mutate({ ...input, password: secret }, { onError: () => setSecret("") });
  };
  const err = signIn.error instanceof SignInError ? signIn.error.key : null;

  return (
    <KeyboardAvoidingView
      style={ui.screen}
      behavior={Platform.OS === "ios" ? "padding" : undefined}
    >
      <View style={ui.card}>
        <Text style={ui.title}>{t("auth.title")}</Text>
        <Text style={ui.sub}>{t("auth.officeSubtitle")}</Text>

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

        <Text style={ui.label}>{t("auth.password")}</Text>
        <TextInput
          style={ui.input}
          value={secret}
          onChangeText={setSecret}
          secureTextEntry
          autoCapitalize="none"
          autoCorrect={false}
          textContentType="password"
          autoComplete="password"
          maxLength={128}
          accessibilityLabel={t("auth.password")}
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
