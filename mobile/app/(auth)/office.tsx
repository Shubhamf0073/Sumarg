import Ionicons from "@expo/vector-icons/Ionicons";
import { useRouter } from "expo-router";
import { useState } from "react";
import { ActivityIndicator, Pressable, TextInput, View } from "react-native";
import {
  MOBILE_RE,
  normalise,
  SCHOOL_CODE_RE,
  SignInError,
  useOfficeSignIn,
} from "../../src/api/auth";
import { t } from "../../src/i18n";
import { AuthShell, useFormStyles } from "../../src/ui/form";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** School office sign-in (owner, admin, transport manager): school code, mobile and the portal password. On success
 * the root layout moves to the staff tabs (alerts inbox and pushes, M8R.27). */
export default function OfficeSignIn() {
  const router = useRouter();
  const theme = useTheme();
  const f = useFormStyles(theme);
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
    <AuthShell roleLabel={t("auth.role.office")}>
      <Text style={f.title}>{t("auth.title")}</Text>
      <Text style={f.sub}>{t("auth.officeSubtitle")}</Text>

      <Text style={f.label}>{t("auth.schoolCode")}</Text>
      <TextInput
        style={f.input}
        value={school}
        onChangeText={setSchool}
        autoCapitalize="none"
        autoCorrect={false}
        placeholder={t("auth.schoolCodeHint")}
        placeholderTextColor={theme.placeholder}
        maxLength={30}
        accessibilityLabel={t("auth.schoolCode")}
      />

      <Text style={f.label}>{t("auth.mobile")}</Text>
      <View style={f.row}>
        <View style={f.prefixBox}>
          <Text style={f.prefix}>+91</Text>
        </View>
        <TextInput
          style={[f.input, f.grow]}
          value={mobile}
          onChangeText={setMobile}
          keyboardType="phone-pad"
          textContentType="telephoneNumber"
          autoComplete="tel"
          placeholder="98765 43210"
          placeholderTextColor={theme.placeholder}
          maxLength={14}
          accessibilityLabel={t("auth.mobile")}
        />
      </View>

      <Text style={f.label}>{t("auth.password")}</Text>
      <TextInput
        style={f.input}
        value={secret}
        onChangeText={setSecret}
        secureTextEntry
        autoCapitalize="none"
        autoCorrect={false}
        textContentType="password"
        autoComplete="password"
        maxLength={128}
        placeholderTextColor={theme.placeholder}
        accessibilityLabel={t("auth.password")}
        onSubmitEditing={submit}
      />

      {err && <Text style={f.error}>{t(err)}</Text>}

      <Pressable
        style={({ pressed }) => [
          f.button,
          (!valid || signIn.isPending) && f.buttonOff,
          pressed && valid && !signIn.isPending && { opacity: 0.86 },
        ]}
        onPress={submit}
        disabled={!valid || signIn.isPending}
        accessibilityRole="button"
      >
        {signIn.isPending ? (
          <ActivityIndicator color={theme.primaryOnFill} />
        ) : (
          <Text style={f.buttonText}>{t("auth.signIn")}</Text>
        )}
      </Pressable>

      <View style={f.divider} />

      <Pressable
        style={({ pressed }) => [f.link, pressed && { opacity: 0.7 }]}
        onPress={() => router.replace("/(auth)/login")}
        accessibilityRole="button"
      >
        <Text style={f.linkText}>{t("auth.parentLink")}</Text>
        <Ionicons name="chevron-forward" size={16} color={theme.primaryInk} />
      </Pressable>

      <Pressable
        style={({ pressed }) => [f.link, pressed && { opacity: 0.7 }]}
        onPress={() => router.replace("/(auth)/staff")}
        accessibilityRole="button"
      >
        <Text style={f.linkText}>{t("auth.staffLink")}</Text>
        <Ionicons name="chevron-forward" size={16} color={theme.primaryInk} />
      </Pressable>
    </AuthShell>
  );
}
