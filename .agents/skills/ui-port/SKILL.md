---
name: ui-port
description: "Build or refine school portal (frontend/src/pages/) and superadmin (frontend/src/admin/) screens in the Hallway & Midnight design system with TanStack Query and IDE browser checks."
---
# School Portal & Superadmin Screen Workflow (`/ui-port`)

Best executed in **Antigravity IDE** (`sr-client-ux` on `Neon` + `jr-ui-i18n` on `Helium`, verified via built-in `browser` subagent and `customer-india` on `Carbon`).

1. **Design & Path Placement**: Build portal screens in `frontend/src/pages/<page>.tsx` and lazy superadmin screens in `frontend/src/admin/<page>.tsx` using the **Hallway & Midnight** design modes (`UI-REDESIGN-01`, `f61382b`) and shared shell primitives (`frontend/src/shell/`). Use `reference/demo/` only to cross-check legacy field coverage (slice reads ≤150 lines; never copy old demo CSS).
2. **Data, Permissions & Feature Switches**:
   - One TanStack Query aggregate hook in `frontend/src/api/<module>.ts` using `schema.d.ts` (`make gen-api`), `limit+1` server paging, and `X-CSRF-Token` on mutations.
   - Format money via `lib/money.ts` (`₹` from paise), IST dates via `lib/dates.ts`, role hints via `lib/perms.ts` (including read-only `423` states), and feature gating (`sos`, `live_location`, `boarding_photos`) from `/api/me` (`M8R.11`).
   - Keep `/admin`, Google Maps, and `reports` lazy-loaded; hide Phase 2/3 modules (Maintenance, Finance, Commissions).
3. **Verification**: Run `npm run typecheck`, `npm run lint`, and `npm run build` in `frontend/`, then inspect `1280x720` and `360x800` viewports + keyboard focus in Antigravity IDE `/browser`. End with `### Next Step`.
