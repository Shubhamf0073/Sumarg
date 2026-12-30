import { useMutation, useQuery } from "@tanstack/react-query";
import * as Notifications from "expo-notifications";
import { Platform } from "react-native";
import appJson from "../../app.json";
import type { StringKey } from "../i18n";
import { installId } from "../session/install";
import { clearSession, saveSession, setMustChangePin } from "../session/store";
import { api } from "./client";

export type AuthConfig = { staging_disable_2fa: boolean };

/** Public auth policy flags; fails closed to false while loading or on any error. */
export async function fetchAuthConfig(): Promise<AuthConfig> {
  try {
    const { data, response } = await api.GET("/api/auth/config");
    if (!response.ok || !data) return { staging_disable_2fa: false };
    return { staging_disable_2fa: data.staging_disable_2fa === true };
  } catch {
    return { staging_disable_2fa: false };
  }
}

export function useAuthConfig() {
  return useQuery({
    queryKey: ["auth", "config"] as const,
    queryFn: fetchAuthConfig,
    retry: false,
    staleTime: 60_000,
  });
}

/** A sign-in failure the screen shows as one translated line. */
export class SignInError extends Error {
  constructor(readonly key: StringKey) {
    super(key);
  }
}

/** Maps a sign-in response to the message the parent sees. No message says whether the mobile is known. */
export function signInErrorKey(
  status: number,
  code?: string,
  wrong: StringKey = "auth.err.badCode",
): StringKey {
  if (status === 429 || code === "rate_limited") return "auth.err.tooMany";
  if (status === 423 || code === "school_closed") return "auth.err.schoolClosed";
  if (code === "secret_change_required") return "auth.err.setPasswordFirst";
  if (status === 401) return wrong;
  if (status === 422 || status === 400) return "auth.err.invalid";
  return "auth.err.network";
}

export type CodeRequest = { school_code: string; mobile: string };

/** Normalises what the parent typed: school code trimmed and lower-cased, mobile without spaces or +91 / leading 0. */
export function normalise(input: CodeRequest): CodeRequest {
  const digits = input.mobile.replace(/\D/g, "");
  const mobile = digits.length > 10 ? digits.replace(/^(91|0)/, "") : digits;
  return { school_code: input.school_code.trim().toLowerCase(), mobile };
}

export const SCHOOL_CODE_RE = /^[a-z0-9-]{3,30}$/;
export const MOBILE_RE = /^[6-9][0-9]{9}$/;
export const CODE_RE = /^[0-9]{6}$/;
/** Crew PINs are 6 digits, like SMS codes. */
export const PIN_RE = CODE_RE;

function extractErrorCode(error: unknown): string | undefined {
  if (typeof error === "string") {
    const trimmed = error.trim();
    if (!trimmed) return undefined;
    try {
      const parsed = JSON.parse(trimmed) as { code?: unknown } | null;
      return typeof parsed?.code === "string" ? parsed.code : undefined;
    } catch {
      return undefined;
    }
  }
  if (typeof error === "object" && error !== null) {
    const code = (error as { code?: unknown }).code;
    return typeof code === "string" ? code : undefined;
  }
  return undefined;
}

async function fail(
  response: Response,
  error: unknown,
  wrong: StringKey = "auth.err.badCode",
): Promise<never> {
  const code = extractErrorCode(error);
  throw new SignInError(signInErrorKey(response.status, code, wrong));
}

export type CodeRequestResult = { stagingDirect: boolean };

type StagingDirectBody = {
  staging_direct?: boolean;
  token?: string;
};

async function parseStagingDirect(
  rawText: unknown,
  principal: "parent" | "student",
): Promise<boolean> {
  if (typeof rawText !== "string") return false;
  const trimmed = rawText.trim();
  if (!trimmed || trimmed === "{}") return false;
  let parsed: StagingDirectBody | null = null;
  try {
    parsed = JSON.parse(trimmed) as StagingDirectBody;
  } catch {
    throw new SignInError("auth.err.network");
  }
  const token = typeof parsed?.token === "string" ? parsed.token.trim() : "";
  if (parsed?.staging_direct === true && token.length > 0) {
    await saveSession({ token, principal });
    return true;
  }
  return false;
}

/** Step 1: ask for an SMS code (202 empty body), or complete 1-step staging zero-2FA login (200 JSON). */
export async function requestCode(body: CodeRequest): Promise<CodeRequestResult> {
  try {
    const id = await installId();
    const { data, error, response } = await api.POST("/api/auth/app/otp", {
      body: { ...body, install_id: id },
      parseAs: "text",
    });
    if (response.status === 202) return { stagingDirect: false };
    if (response.status === 200) {
      const stagingDirect = await parseStagingDirect(data, "parent");
      if (stagingDirect) return { stagingDirect: true };
      throw new SignInError("auth.err.network");
    }
    return await fail(response, error);
  } catch (e) {
    throw e instanceof SignInError ? e : new SignInError("auth.err.network");
  }
}

export function useRequestCode() {
  return useMutation({ mutationFn: requestCode });
}

/** Step 2: the code → a parent session, kept in the keystore. The parent tabs then register for push. */
export function useVerifyCode() {
  return useMutation({
    mutationFn: async (input: CodeRequest & { code: string }) => {
      try {
        const { data, error, response } = await api.POST("/api/auth/app/otp/verify", {
          body: { ...input, install_id: await installId() },
        });
        if (!data) return await fail(response, error);
        await saveSession({ token: data.token, principal: "parent" });
      } catch (e) {
        throw e instanceof SignInError ? e : new SignInError("auth.err.network");
      }
    },
  });
}

/** Student OTP step 1: 200 empty body (anti-oracle), or 200 staging_direct session on staging zero-2FA. */
export async function requestStudentCode(body: CodeRequest): Promise<CodeRequestResult> {
  try {
    const id = await installId();
    const { data, error, response } = await api.POST("/api/student/auth/otp/send", {
      body: { ...body, install_id: id },
      parseAs: "text",
    });
    if (response.status !== 200) return await fail(response, error);
    const stagingDirect = await parseStagingDirect(data, "student");
    return { stagingDirect };
  } catch (e) {
    throw e instanceof SignInError ? e : new SignInError("auth.err.network");
  }
}

export function useRequestStudentCode() {
  return useMutation({ mutationFn: requestStudentCode });
}

/** Student OTP step 2: scoped student code → a student session kept in the keystore. */
export async function verifyStudentCode(input: CodeRequest & { code: string }): Promise<void> {
  try {
    const { data, error, response } = await api.POST("/api/student/auth/otp/verify", {
      body: { ...input, install_id: await installId() },
    });
    if (!data) return await fail(response, error);
    await saveSession({ token: data.token, principal: "student" });
  } catch (e) {
    throw e instanceof SignInError ? e : new SignInError("auth.err.network");
  }
}

export function useVerifyStudentCode() {
  return useMutation({ mutationFn: verifyStudentCode });
}

/** Driver/attendant sign-in: school code, mobile and PIN → a crew session; an admin-set PIN must be changed first. */
export function useStaffSignIn() {
  return useMutation({
    mutationFn: async (input: CodeRequest & { pin: string }) => {
      try {
        const { data, error, response } = await api.POST("/api/auth/app/pin", {
          body: { ...input, install_id: await installId() },
        });
        if (!data) return await fail(response, error, "auth.err.badPin");
        const mustChangePin = data.user?.must_change_secret === true;
        await saveSession({
          token: data.token,
          principal: "driver",
          ...(mustChangePin ? { mustChangePin } : {}),
        });
      } catch (e) {
        throw e instanceof SignInError ? e : new SignInError("auth.err.network");
      }
    },
  });
}

/**
 * Owner, admin or transport manager: school code, mobile and portal password → a staff app session (alerts inbox and
 * pushes, M8R.27). A password an admin set is refused until it is changed on the portal.
 */
export function useOfficeSignIn() {
  return useMutation({
    mutationFn: async (input: CodeRequest & { password: string }) => {
      try {
        const { data, error, response } = await api.POST("/api/auth/app/password", {
          body: { ...input, install_id: await installId() },
        });
        if (!data) return await fail(response, error, "auth.err.badPassword");
        await saveSession({ token: data.token, principal: "staff" });
      } catch (e) {
        throw e instanceof SignInError ? e : new SignInError("auth.err.network");
      }
    },
  });
}

/** Maps a change-PIN response to one line. 409: changed or reset meanwhile — the session is gone, sign in again. */
export function changePinErrorKey(status: number, code?: string): StringKey {
  if (code === "current_secret_wrong") return "pin.err.wrong";
  if (code === "value_invalid") return "pin.err.same";
  if (status === 409) return "pin.err.changed";
  if (status === 423) return "pin.err.readOnly";
  if (status === 400 || status === 422) return "pin.err.invalid";
  return "auth.err.network";
}

/** Change own PIN (current + new). Success: the session stays and the driver tabs open. */
export function useChangePin() {
  return useMutation({
    mutationFn: async (body: { current_pin: string; new_pin: string }) => {
      try {
        const { error, response } = await api.POST("/api/crew/me/pin", { body });
        if (response.status === 204) {
          await setMustChangePin(false);
          return;
        }
        const code = (error as { code?: string } | undefined)?.code;
        if (response.status === 409) await clearSession();
        throw new SignInError(changePinErrorKey(response.status, code));
      } catch (e) {
        throw e instanceof SignInError ? e : new SignInError("auth.err.network");
      }
    },
  });
}

/**
 * This device's FCM token. Android's device token already is one. iOS's is an APNs token, which FCM refuses: getting
 * it registers the app with APNs, then Firebase's iOS SDK (linked on iOS only, react-native.config.js) maps it to an
 * FCM token (M4.4 decision 2026-12-16: FCM HTTP v1 is the only sender path).
 */
async function fcmToken(): Promise<string | null> {
  const device = await Notifications.getDevicePushTokenAsync();
  if (Platform.OS !== "ios") return typeof device.data === "string" ? device.data : null;
  const { getMessaging, getToken } = await import("@react-native-firebase/messaging");
  return await getToken(getMessaging());
}

/**
 * Registers this install's FCM token for the signed-in session. Never the Expo push service (docs/02 A10). Silent on
 * refusal or failure: the app works without push, and it is retried on next sign-in.
 */
export async function registerPushToken(): Promise<void> {
  try {
    const perm = await Notifications.requestPermissionsAsync();
    if (!perm.granted) return;
    const token = await fcmToken();
    if (!token) return;
    await api.POST("/api/auth/push-token", {
      body: {
        platform: Platform.OS === "ios" ? "ios" : "android",
        fcm_token: token,
        app_version: appJson.expo.version,
      },
    });
  } catch {
    // no permission, no Play services, offline: try again next time
  }
}
