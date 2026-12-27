import { useQuery } from "@tanstack/react-query";
import { api } from "./api/client";

/**
 * Product switches, from the server (M8R.11): `GET /api/me` reports them for the signed-in school, so turning one on
 * needs no app release. Live location and boarding photos are on only when the server config and the school's own
 * setting are; SOS follows the config. Everything is off until the answer arrives, and stays off if it fails.
 *
 * Phase 1 has all of them off (docs/02 A33, A34): no crew SOS button; no Tracking tab, "Track the bus", ETA or stop
 * names for parents (until the tracker vendor's positions flow, M8R.2); no photo links on boardings.
 */
export type Features = { sos: boolean; live_location: boolean; boarding_photos: boolean };
export type InstitutionKind = "school" | "university" | "trust";

export const FEATURES_OFF: Features = { sos: false, live_location: false, boarding_photos: false };

export const meKey = ["me"] as const;

type MeData = { features: Features; institutionKind: InstitutionKind };

let latest: Features = FEATURES_OFF;
let latestKind: InstitutionKind = "school";

/** The last switches the server reported, for code outside React (a tapped push's link). */
export function currentFeatures(): Features {
  return latest;
}

/** The last institution kind the server reported, for code outside React. */
export function currentInstitutionKind(): InstitutionKind {
  return latestKind;
}

/** Forgets the switches (sign-out): the next school's come from its own /api/me. */
export function resetFeatures() {
  latest = FEATURES_OFF;
  latestKind = "school";
}

async function loadMe(): Promise<MeData> {
  const { data, response } = await api.GET("/api/me");
  if (!response.ok || !data) throw new Error(`me: ${response.status}`);
  latest = data.features ?? FEATURES_OFF;
  latestKind = data.school?.institution_kind ?? "school";
  return { features: latest, institutionKind: latestKind };
}

/** The signed-in school's switches; off while loading, offline or on an error. */
export function useFeatures(): Features {
  const q = useQuery({
    queryKey: meKey,
    queryFn: loadMe,
    staleTime: 5 * 60_000,
    select: (d) => d.features,
  });
  return q.data ?? FEATURES_OFF;
}

/** The signed-in institution's vocabulary kind (`school` default while loading, offline or on an error). */
export function useInstitutionKind(): InstitutionKind {
  const q = useQuery({
    queryKey: meKey,
    queryFn: loadMe,
    staleTime: 5 * 60_000,
    select: (d) => d.institutionKind,
  });
  return q.data ?? "school";
}
