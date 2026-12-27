import { deepLink } from "../parent/format";
import { homeGroup, type Session } from "../session/principal";
import { staffDeepLink } from "../staff/format";
import { studentDeepLink } from "../student/format";

type Obj = Record<string, unknown>;

function obj(v: unknown): Obj | null {
  return typeof v === "object" && v !== null && !Array.isArray(v) ? (v as Obj) : null;
}

/**
 * The push's `data` (docs/05 §6: event, notification_id, screen and ids). Where it lands depends on the platform and
 * on whether the app was open: `content.data`, Android's FCM `remoteMessage.data`, or iOS's APNs payload, where FCM
 * puts the data keys at the top level. The first one naming a `screen` wins.
 */
export function pushData(request: unknown): Obj | null {
  const r = obj(request);
  const trigger = obj(r?.trigger);
  const candidates = [
    obj(obj(r?.content)?.data),
    obj(obj(trigger?.remoteMessage)?.data),
    obj(trigger?.payload),
  ];
  return candidates.find((c) => typeof c?.screen === "string") ?? null;
}

/**
 * Where a tapped push opens: for a signed-in parent, the parent screen its `data.screen` names (the notifications
 * list's own rule); for a signed-in student, the student console screen; for signed-in staff, the alerts inbox with
 * the pushed alert picked out (M8R.27). Signed out, a driver, or the PIN screen: nothing; the link is dropped, not
 * kept for whoever signs in next.
 */
export function tapTarget(request: unknown, session: Session | null): ReturnType<typeof deepLink> {
  const group = homeGroup(session);
  if (group !== "(parent)" && group !== "(student)" && group !== "(staff)") return null;
  const data = pushData(request);
  if (!data) return null;
  if (group === "(staff)") return staffDeepLink(data);
  if (group === "(student)") return studentDeepLink(data);
  return deepLink(data);
}
