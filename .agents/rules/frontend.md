---
trigger: glob
globs: "frontend/**"
description: "React school portal and superadmin UI rules (Hallway & Midnight modes, Rev R feature switches)."
---
# Frontend Portal Rules (`frontend/`)

- **Design System & Layout**: Portal pages live in `frontend/src/pages/` and lazy superadmin pages in `frontend/src/admin/`, styled with the **Hallway & Midnight** theme modes landed in `UI-REDESIGN-01` (`f61382b`). Treat `reference/demo/` strictly as a read-only historical functional reference—never overwrite Hallway/Midnight tokens with legacy demo styles.
- **State & API**: TanStack Query only (no extra state libraries). One hook per screen aggregate in `src/api/<module>.ts` typed from generated `src/api/schema.d.ts` (`make gen-api`—never edit by hand, never read whole). `openapi-fetch` attaches `X-CSRF-Token` from `__Host-sf_csrf` on all non-GET mutations.
- **Formatting & Feature Gating**: Money strictly via `lib/money.ts` (integer paise → `₹` formatted); dates via `lib/dates.ts` (IST); role UI hints via `lib/perms.ts` (server always enforces). Read server-driven feature flags (`features{sos, live_location, boarding_photos}`) from `/api/me` (`M8R.11`)—keep SOS UI/siren and tap-photo controls hidden while disabled.
- **Polling & Lazy Chunks**: Keep `/admin`, Google Maps (`Live`/`Trip` map & `/routes/:id` editor), and `reports` lazy-loaded. `Live` opens in list view and polls every 30 s only while visible. Global 10 s background-capable polling is permitted **only** for the staff alert notification bell (`useOpenAlerts`, `M8R.28`, high/critical sorted first) and `useOpenSos` solely when `features.sos` is enabled.
- **Verification**: Biome auto-formats on write; run `npm run typecheck`, `npm run lint`, and `npm run build` before finishing, and verify in Antigravity IDE `/browser` at `1280x720` and `360x800`.
