import { useLocalSearchParams, useRouter } from "expo-router";
import { useEffect, useState } from "react";
import { ActivityIndicator, Pressable, TextInput, View } from "react-native";
import {
  CODE_RE,
  SignInError,
  useRequestCode,
  useRequestStudentCode,
  useVerifyCode,
  useVerifyStudentCode,
} from "../../src/api/auth";
import { t } from "../../src/i18n";
import { AuthShell, useFormStyles } from "../../src/ui/form";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** Seconds before "send a new code" is offered (the server allows 3 codes per mobile per hour). */
const RESEND_AFTER = 60;

/** Parent or student sign-in, step 2: the 6-digit SMS code. On success the root layout moves to that role's tabs. */
export default function Verify() {
  const router = useRouter();
  const theme = useTheme();
  const f = useFormStyles(theme);
  const {
    school_code = "",
    mobile = "",
    role = "parent",
  } = useLocalSearchParams<{
    school_code: string;
    mobile: string;
    role?: string;
  }>();
  const isStudent = role === "student";
  const [code, setCode] = useState("");
  const [wait, setWait] = useState(RESEND_AFTER);
  const parentVerify = useVerifyCode();
  const studentVerify = useVerifyStudentCode();
  const parentResend = useRequestCode();
  const studentResend = useRequestStudentCode();
  const verify = isStudent ? studentVerify : parentVerify;
  const resend = isStudent ? studentResend : parentResend;

  useEffect(() => {
    if (wait <= 0) return;
    const id = setTimeout(() => setWait((w) => w - 1), 1000);
    return () => clearTimeout(id);
  }, [wait]);

  const valid = CODE_RE.test(code);
  const submit = (c = code) => {
    if (!CODE_RE.test(c) || verify.isPending) return;
    verify.mutate({ school_code, mobile, code: c });
  };
  const again = () =>
    resend.mutate(
      { school_code, mobile },
      {
        onSuccess: (res) => {
          if (res?.stagingDirect) return;
          setCode("");
          verify.reset();
          setWait(RESEND_AFTER);
        },
      },
    );
  const failure = verify.error ?? resend.error;
  const err = failure instanceof SignInError ? failure.key : null;

  return (
    <AuthShell roleLabel={t(isStudent ? "auth.role.student" : "auth.role.parent")}>
      <Text style={f.title}>{t("auth.enterCode")}</Text>
      <Text style={f.sub}>
        {t("auth.codeSentTo")} +91 {mobile}
      </Text>

      <TextInput
        style={[f.input, f.code]}
        value={code}
        onChangeText={(v) => {
          const c = v.replace(/\D/g, "").slice(0, 6);
          setCode(c);
          if (c.length === 6) submit(c);
        }}
        keyboardType="number-pad"
        textContentType="oneTimeCode"
        autoComplete="sms-otp"
        autoFocus
        maxLength={6}
        placeholder="••••••"
        placeholderTextColor={theme.placeholder}
        accessibilityLabel={t("auth.enterCode")}
      />

      {err && <Text style={f.error}>{t(err)}</Text>}

      <Pressable
        style={({ pressed }) => [
          f.button,
          (!valid || verify.isPending) && f.buttonOff,
          pressed && valid && !verify.isPending && { opacity: 0.86 },
        ]}
        onPress={() => submit()}
        disabled={!valid || verify.isPending}
        accessibilityRole="button"
      >
        {verify.isPending ? (
          <ActivityIndicator color={theme.primaryOnFill} />
        ) : (
          <Text style={f.buttonText}>{t("auth.signIn")}</Text>
        )}
      </Pressable>

      <Text style={f.hint}>{t("auth.noCodeHint")}</Text>

      <View style={f.divider} />

      <Pressable
        style={f.linkCenter}
        onPress={again}
        disabled={wait > 0 || resend.isPending}
        accessibilityRole="button"
      >
        <Text style={[f.linkText, wait > 0 && f.linkOff]}>
          {wait > 0 ? `${t("auth.resendIn")} ${wait}s` : t("auth.resend")}
        </Text>
      </Pressable>
      <Pressable
        style={({ pressed }) => [f.linkCenter, pressed && { opacity: 0.7 }]}
        onPress={() => router.back()}
        accessibilityRole="button"
      >
        <Text style={f.linkText}>{t("auth.changeNumber")}</Text>
      </Pressable>
    </AuthShell>
  );
}
