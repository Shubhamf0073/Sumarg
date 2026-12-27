import { useLocalSearchParams, useRouter } from "expo-router";
import { useState } from "react";
import { ActivityIndicator, Pressable, TextInput, View } from "react-native";
import {
  MOBILE_RE,
  normalise,
  SCHOOL_CODE_RE,
  SignInError,
  useRequestCode,
  useRequestStudentCode,
} from "../../src/api/auth";
import { t } from "../../src/i18n";
import {
  type AuthRoleOption,
  AuthShell,
  RoleSwitcher,
  useFormStyles,
} from "../../src/ui/form";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** Parent & student sign-in, step 1: institution code and mobile → an SMS code. */
export default function Login() {
  const router = useRouter();
  const params = useLocalSearchParams<{ role?: string }>();
  const theme = useTheme();
  const f = useFormStyles(theme);
  const [role, setRole] = useState<"parent" | "student">(
    params.role === "student" ? "student" : "parent",
  );
  const [school, setSchool] = useState("");
  const [mobile, setMobile] = useState("");
  const parentRequest = useRequestCode();
  const studentRequest = useRequestStudentCode();
  const request = role === "student" ? studentRequest : parentRequest;
  const input = normalise({ school_code: school, mobile });
  const valid = SCHOOL_CODE_RE.test(input.school_code) && MOBILE_RE.test(input.mobile);

  const onRoleSelect = (next: AuthRoleOption) => {
    if (next === "crew") {
      router.replace("/(auth)/staff");
      return;
    }
    if (next === "office") {
      router.replace("/(auth)/office");
      return;
    }
    parentRequest.reset();
    studentRequest.reset();
    setRole(next);
  };

  const submit = () => {
    if (!valid || request.isPending) return;
    request.mutate(input, {
      onSuccess: () =>
        router.push({ pathname: "/(auth)/verify", params: { ...input, role } }),
    });
  };
  const err = request.error instanceof SignInError ? request.error.key : null;

  return (
    <AuthShell roleLabel={t(role === "student" ? "auth.role.student" : "auth.role.parent")}>
      <RoleSwitcher active={role} onSelect={onRoleSelect} />
      <Text style={f.title}>{t("auth.title")}</Text>
      <Text style={f.sub}>
        {t(role === "student" ? "auth.studentSubtitle" : "auth.parentSubtitle")}
      </Text>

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
    </AuthShell>
  );
}
