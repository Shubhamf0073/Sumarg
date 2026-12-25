---
name: mobile-screen
description: "Build or refine Expo app screens across parent, driver/attendant, and school-staff tab sets in Hallway & Midnight modes with en/gu/hi i18n, custom Android Text, and feature-switch gating."
---
# Expo Mobile 3-Role Screen Workflow (`/mobile-screen`)

Best built with `sr-client-ux` (`Neon`) + `jr-ui-i18n` & `jr-test-sim` (`Helium`), followed by `customer-india` (`Carbon`).

1. **Role & Contract**: Confirm `/parent/*`, `/crew/*`, or `/school/*` contract in `docs/04-api.md` (`/api-endpoint` first if missing). Place routes under `mobile/app/(parent)/`, `mobile/app/(driver)/`, or `mobile/app/(staff)/` (`M8R.27`).
2. **Hallway/Midnight UX & Android Font Rule**:
   - Preserve Hallway & Midnight modes (`f61382b`), `48–50 px` sunlight-readable touch targets, and `360 px` narrow-screen fit.
   - **Always use the app's custom `<Text>` wrapper** (never import raw `Text` from `react-native`, preventing Android text clipping, `M11.4`).
   - Add all strings to `mobile/src/i18n/{en,gu,hi}.json` with natural Gujarati/Hindi phrasing.
3. **Feature Switches, Polling & States**:
   - Gate SOS, live map/tracking tab, stop names, and boarding photos from `/api/me` `features{sos, live_location, boarding_photos}` (`M8R.11`).
   - Poll live views every 10 s **strictly while screen is focused and app is active** (`useFocusEffect` + `AppState`).
   - Cover loading skeleton, empty state, offline cached banner, `20 s` network stall timeout (`M11.4`), `401 → login`, and `409 no_trip`.
4. **Checks**: Run `npm run typecheck`, `npm run lint`, and `npm test` (including Jest feature-switch render tests) in `mobile/`. End with `### Next Step`.
