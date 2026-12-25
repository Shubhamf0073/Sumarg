---
trigger: glob
globs: "mobile/**"
description: "Expo React Native 3-role app rules (parent, driver/attendant, school staff; Hallway & Midnight; Rev R)."
---
# Mobile App Rules (`mobile/`, Expo SDK 54)

- **Three Role Tab Sets**: One app serving **parents** (`app/(parent)`), **drivers/attendants** (`app/(driver)`), and **school staff** (`app/(staff)` — owners, admins, transport managers receiving high/critical alert pushes, `M8R.27`), plus `app/(auth)`. The authenticated session principal selects the active navigator. No student login exists.
- **Visuals, Typography & i18n**: Preserve **Hallway & Midnight** modes (`UI-REDESIGN-01`), 48–50 px sunlight-friendly tap targets, and clean rendering at 360 px width. **Always use the app's custom `<Text>` component** that sets the Android font (lint forbids raw `react-native` `Text` to prevent Android text clipping, `M11.4`). All user-facing strings live in `src/i18n/{en,gu,hi}.json`.
- **Feature Gating (`M8R.11`)**: Gate live tracking tab/links, SOS controls, and boarding-photo UI from `/api/me` `features{sos, live_location, boarding_photos}` (default off until answered). Manual crew marks send no phone GPS so stop names aren't falsified (`M8R.10`).
- **Data, Auth & Polling**: TanStack Query hooks in `src/api/` using generated `src/api/schema.d.ts` (`make gen-api`). Session tokens live in `expo-secure-store` only (never `AsyncStorage` or logs); `401` routes cleanly to sign-in. Live screens poll every 10 s **only while focused and app is active** (`useFocusEffect` + `AppState`).
- **Push & Location Privacy**: Register **FCM** tokens on both Android and iOS (`@react-native-firebase/messaging` v26 on iOS, `M5.3`; never Expo's push service). Zero analytics/ad SDKs. Precise foreground + background (`Always`) location permission is requested for crew only after an in-app prominent disclosure, active strictly during a running trip (`M8R.30`, stopping on trip end/`401`/`404`/`409`/sign-out), never blocking trip start if denied, and never requested for parents or school staff.
- **Dependencies & Checks**: Upgrade Expo packages only via `npx expo install --fix` after `/add-dependency` human approval. Run `npm run typecheck`, `npm run lint`, and `npm test` (Jest render + feature-switch tests).
