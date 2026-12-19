import { useAdminMe } from "../api/admin";
import { useMe } from "../api/auth";

/**
 * Product switches, from the server (M8R.11): `GET /api/me` reports them per school and `GET /api/admin/me` the
 * server-wide halves, so turning one on needs no portal release. Off until the answer arrives. Phase 1 has all of
 * them off (docs/02 A33, A34): no SOS siren, no "Clear SOS at the unit", no tap-photo settings in the new-school
 * wizard. Past SOS alerts still list and resolve as alerts.
 */
export type Features = { sos: boolean; live_location: boolean; boarding_photos: boolean };

export const FEATURES_OFF: Features = { sos: false, live_location: false, boarding_photos: false };

/** The signed-in school's switches. */
export function useFeatures(): Features {
  return useMe().data?.features ?? FEATURES_OFF;
}

/** The server-wide switches, for Previa staff screens. */
export function useAdminFeatures(): Features {
  return useAdminMe().data?.features ?? FEATURES_OFF;
}
