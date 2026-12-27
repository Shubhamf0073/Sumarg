/** staff: an owner, admin or transport manager on the staff app (alerts inbox and pushes, M8R.27). */
export type Principal = "parent" | "student" | "driver" | "staff";

export type Session = {
  /** `<tenant_id>.<token>`; sent as a bearer header, never logged. */
  token: string;
  principal: Principal;
  /** Driver/attendant still on the PIN an admin set: only the change-PIN screen until it is changed. */
  mustChangePin?: boolean;
};

export type Group = "(auth)" | "(parent)" | "(student)" | "(driver)" | "(staff)" | "(pin)";

/** Group URLs are shared, so each group's landing screen has a unique file name. */
export const LANDING = {
  "(auth)": "/(auth)/login",
  "(parent)": "/(parent)/parent-home",
  "(student)": "/(student)/student-home",
  "(driver)": "/(driver)/driver-home",
  "(staff)": "/(staff)/staff-alerts",
  "(pin)": "/(pin)/change-pin",
} as const;

/** The session's principal picks the route group; no session means the auth stack, an admin-set PIN the change screen. */
export function homeGroup(session: Session | null): Group {
  if (!session) return "(auth)";
  if (session.principal === "parent") return "(parent)";
  if (session.principal === "student") return "(student)";
  if (session.principal === "staff") return "(staff)";
  return session.mustChangePin ? "(pin)" : "(driver)";
}

/**
 * Where the root layout sends the user, or null to stay. Nothing moves until the session is loaded and the root
 * navigator is mounted (expo-router refuses navigation before that). Any screen outside the user's group — the start
 * address `/`, a stale deep link, another group — goes to that group's landing screen.
 */
export function redirectTarget(
  ready: boolean,
  navigatorReady: boolean,
  session: Session | null,
  group: string | undefined,
): (typeof LANDING)[Group] | null {
  if (!ready || !navigatorReady) return null;
  const wanted = homeGroup(session);
  return group === wanted ? null : LANDING[wanted];
}
