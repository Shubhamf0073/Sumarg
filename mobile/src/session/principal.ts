export type Principal = "parent" | "driver";

export type Session = {
  /** `<tenant_id>.<token>`; sent as a bearer header, never logged. */
  token: string;
  principal: Principal;
  /** Driver/attendant still on the PIN an admin set: only the change-PIN screen until it is changed. */
  mustChangePin?: boolean;
};

export type Group = "(auth)" | "(parent)" | "(driver)" | "(pin)";

/** Group URLs are shared, so each group's landing screen has a unique file name. */
export const LANDING = {
  "(auth)": "/(auth)/login",
  "(parent)": "/(parent)/parent-home",
  "(driver)": "/(driver)/driver-home",
  "(pin)": "/(pin)/change-pin",
} as const;

/** The session's principal picks the route group; no session means the auth stack, an admin-set PIN the change screen. */
export function homeGroup(session: Session | null): Group {
  if (!session) return "(auth)";
  if (session.principal === "parent") return "(parent)";
  return session.mustChangePin ? "(pin)" : "(driver)";
}
