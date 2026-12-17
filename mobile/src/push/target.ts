import { deepLink } from "../parent/format";
import { homeGroup, type Session } from "../session/principal";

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
 * Where a tapped push opens: the parent screen its `data.screen` names (the notifications list's own rule), only for a
 * signed-in parent on the parent screens. Signed out, a driver, or the PIN screen: nothing; the link is dropped, not
 * kept for whoever signs in next.
 */
export function tapTarget(request: unknown, session: Session | null): ReturnType<typeof deepLink> {
  if (homeGroup(session) !== "(parent)") return null;
  const data = pushData(request);
  return data ? deepLink(data) : null;
}
