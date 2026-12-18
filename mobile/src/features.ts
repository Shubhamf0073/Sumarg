/**
 * Product switches. SOS is off for every school in Phase 1 (human decision 2026-12-18, docs/02 A34, docs/05 §7):
 * the crew's SOS button is hidden. The server's SOS endpoints stay, unused.
 */
export const SOS_ENABLED = false;
/**
 * Rev R units send no position (docs/02 A34): until the tracker vendor's GPS API is live (M8R.2) parents get no live
 * map, no ETA and no stop names — the Tracking tab and "Track the bus" are hidden. Turn on with M8R.2.
 */
export const LIVE_LOCATION_ENABLED = false;
/** Rev R units take no boarding photos (docs/02 A33): photo links stay hidden on boardings. */
export const BOARDING_PHOTOS_ENABLED = false;
