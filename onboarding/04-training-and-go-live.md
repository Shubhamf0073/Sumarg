# 04 — Training, parent invites, go-live and hypercare

## Crew training (45 minutes per batch, in Gujarati/Hindi, at the depot)
1. Install the app, sign in with school code + mobile + PIN (set on first login).
2. Before the trip: inspection checklist; Start trip (scheduled trips also auto-start when the unit reads cards).
3. During the trip: boarding is **tapless UHF** — children simply carry their card in their lanyard or bag (door pod
   LED blinks green on reads); use **Manual mark** only when a card is forgotten or damaged; never mark a child who is
   not on the bus.
4. End trip: the app warns if a child has not got off — **check every seat** before ending (the unit also runs
   empty-bus scans after ignition off and alerts if a card/child remains on board).
5. Hand out the quick card (`quick-cards/driver-attendant.md`).

## Transport desk training (60 minutes)
Live board, alerts inbox (acknowledge/resolve `left_on_bus`, `not_on_bus`, and offline-unit alerts), absences and
requests, crew and vehicle documents expiry, reports, adding/moving a student, issuing a replacement UHF card.
Alert bell and sound: the browser keeps the portal silent until someone clicks or types on it, also after the tab
reloads or reopens by itself — the top bar then shows "Alert sounds are off — click to turn them on". Click once
on the portal every time it is opened, and sign the transport desk in to the staff app for pushes (they don't
depend on an open tab).

## Parent invites
- The school sends the invite SMS (DLT template "Invite", docs/15 §5) from the portal; also a WhatsApp message in
  class groups with the same link, and an A4 **QR poster** at the gate and in the bus.
- Parents install, enter school code + mobile → OTP → see their children. Unknown mobiles get the same neutral
  response (docs/05) — the school adds them if needed.
- Target: **≥ 70 % of transport students with at least one active guardian by day 10.**

## Go-live day
- Previa support watches both runs on the live board; one person on call for the transport desk.
- Check per bus: trip started, UHF door reads and cabin scans arriving, boarding/alighting pushes going out (and live
  map/ETA pushes when the school's AIS-140 live tracking switch is enabled), trip ended with everyone dropped and
  empty-bus scans clear.

## Hypercare (days 1–10): daily one-page report to the school
| Metric | Target |
|---|---|
| Buses reporting during runs | 100 % |
| UHF read coverage (UHF reads ÷ students expected on board) | ≥ 95 % by day 5 |
| Manual marks | < 5 % by day 5 (higher = card placement or reader/antenna issue) |
| Parent activation | ≥ 70 % by day 10 |
| Empty-bus `left_on_bus` false alarms | 0 after day 3 (else check spare/unassigned cards near the bus) |
| Units offline > 30 min during a run | 0 |

Close hypercare when the targets hold for three days; set `onboarding_stage = live`.
