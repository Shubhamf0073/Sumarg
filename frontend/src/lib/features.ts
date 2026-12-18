/**
 * Product switches. SOS is off for every school in Phase 1 (human decision 2026-12-18, docs/02 A34, docs/05 §7):
 * no SOS siren in the portal and no "Clear SOS at the unit". Past SOS alerts still list and resolve as alerts.
 */
export const SOS_ENABLED = false;
/** Rev R units take no boarding photos (docs/02 A33): the new-school wizard hides the tap-photo settings. */
export const BOARDING_PHOTOS_ENABLED = false;
