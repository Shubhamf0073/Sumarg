import Ionicons from "@expo/vector-icons/Ionicons";
import { useRouter } from "expo-router";
import { useState } from "react";
import { ActivityIndicator, Pressable, TextInput, View } from "react-native";
import {
  MOBILE_RE,
  normalise,
  SCHOOL_CODE_RE,
  SignInError,
  useRequestCode,
} from "../../src/api/auth";
import { t } from "../../src/i18n";
import { AuthShell, useFormStyles } from "../../src/ui/form";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** Parent sign-in, step 1: school code (from the invite) and mobile → an SMS code. */
export default function Login() {
  const router = useRouter();
  const theme = useTheme();
  const f = useFormStyles(theme);
  const [school, setSchool] = useState("");
  const [mobile, setMobile] = useState("");
  const request = useRequestCode();
  const input = normalise({ school_code: school, mobile });
  const valid = SCHOOL_CODE_RE.test(input.school_code) && MOBILE_RE.test(input.mobile);

  const submit = () => {
    if (!valid || request.isPending) return;
    request.mutate(input, {
      onSuccess: () => router.push({ pathname: "/(auth)/verify", params: input }),
    });
  };
  const err = request.error instanceof SignInError ? request.error.key : null;

  return (
    <AuthShell roleLabel={t("auth.role.parent")}>
      <Text style={f.title}>{t("auth.title")}</Text>
      <Text style={f.sub}>{t("auth.parentSubtitle")}</Text>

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
          onSubmitEditing={submit}
        />
      </View>

      {err && <Text style={f.error}>{t(err)}</Text>}

      <Pressable
        style={({ pressed }) => [
          f.button,
          (!valid || request.isPending) && f.buttonOff,
          pressed && valid && !request.isPending && { opacity: 0.86 },
        ]}
        onPress={submit}
        disabled={!valid || request.isPending}
        accessibilityRole="button"
      >
        {request.isPending ? (
          <ActivityIndicator color={theme.primaryOnFill} />
        ) : (
          <Text style={f.buttonText}>{t("auth.sendCode")}</Text>
        )}
      </Pressable>

      <View style={f.divider} />

      <Pressable
        style={({ pressed }) => [f.link, pressed && { opacity: 0.7 }]}
        onPress={() => router.replace("/(auth)/staff")}
        accessibilityRole="button"
      >
        <Text style={f.linkText}>{t("auth.staffLink")}</Text>
        <Ionicons name="chevron-forward" size={16} color={theme.primaryInk} />
      </Pressable>

      <Pressable
        style={({ pressed }) => [f.link, pressed && { opacity: 0.7 }]}
        onPress={() => router.replace("/(auth)/office")}
        accessibilityRole="button"
      >
        <Text style={f.linkText}>{t("auth.officeLink")}</Text>
        <Ionicons name="chevron-forward" size={16} color={theme.primaryInk} />
      </Pressable>
    </AuthShell>
  );
}
