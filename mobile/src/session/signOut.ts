import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "../api/client";
import { stopCrewTripLocation } from "../driver/tripLocation";
import { resetFeatures } from "../features";
import { clearSession } from "./store";

/** How long sign-out waits for the server before dropping the session on the phone anyway. */
export const SIGN_OUT_WAIT_MS = 5_000;

type Deps = {
  logout: () => Promise<unknown>;
  clearCache: () => void;
  clearSession: () => Promise<void>;
  stopLocation?: () => Promise<void>;
  waitMs?: number;
};

/**
 * Ends the session on the server if it answers within a few seconds, then always drops it on the phone: offline or
 * on a stalled connection the button must still sign out (the server session then expires on its own). The root
 * layout moves to the sign-in screen once the session is gone.
 */
export async function signOut({
  logout,
  clearCache,
  clearSession,
  stopLocation = stopCrewTripLocation,
  waitMs = SIGN_OUT_WAIT_MS,
}: Deps) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const wait = new Promise<void>((resolve) => {
    timer = setTimeout(resolve, waitMs);
  });
  try {
    await Promise.race([logout().catch(() => undefined), wait]);
  } finally {
    clearTimeout(timer);
  }
  await stopLocation().catch(() => undefined);
  clearCache();
  await clearSession();
}

/** Sign-out for any screen: parent More, crew More and the change-PIN screen. */
export function useSignOut() {
  const qc = useQueryClient();
  const [leaving, setLeaving] = useState(false);
  const run = async () => {
    if (leaving) return;
    setLeaving(true);
    try {
      await signOut({
        logout: () => api.POST("/api/auth/logout"),
        clearCache: () => {
          qc.clear();
          resetFeatures();
        },
        clearSession,
      });
    } finally {
      setLeaving(false);
    }
  };
  return { signOut: () => void run(), leaving };
}
