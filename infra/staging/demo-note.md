# Sumarg demo — portal and apps

<!-- Shubham: after each new `eas build --profile staging --platform android`, replace the APK link; then copy everything below the line into the message you share. Send the
     password and PIN in a separate message to the same people only (`grep ^DEMO_` on `infra/staging/.env` on the Mac; never paste that output into git or a group chat).
     Never write them into this file: it is in git. -->

---

**Sumarg** is Previa Softwares' campus and school-transport platform. Every bus or shuttle gets a tapless Rev R UHF
boarding unit that records each rider getting on and off and sweeps the cabin after stops and after parking.
Institutions run operations in the web command center, and parents, students, bus crew, and transport office staff use
one unified mobile app.

This staging environment holds **two made-up demo institutions** (zero real personal data; every person is a role label
such as `Student-1` or `Parent A of Student-1`, and no real SMS or pushes are sent):
- **K-12 School (`demo`)**: 2 campuses (Bopal & Satellite), 4 buses, 8 routes, 64 students (guardian-only app access).
- **University (`demo-uni`)**: 2 campuses (Engineering & Law/Management), 2 shuttles, 4 routes, 32 students with
  **Student** app sign-in, live-ticking IST Digital Campus Bus Pass, and student self-absence enabled.

**Web command center:** https://staging-sumarg.previasoftwares.com (institution code `demo` or `demo-uni`)

| Sign in as (works for both `demo` and `demo-uni`) | Mobile number | With |
|---|---|---|
| Owner | 9800000001 | the demo password |
| Admin | 9800000002 | the demo password |
| Transport Manager, Campus 1 | 9800000003 | the demo password |
| Transport Manager, Campus 2 | 9800000004 | the demo password |

**Phone app (Android):** https://staging-sumarg.previasoftwares.com/downloads/sumarg-staging.apk
Open the link on the phone, download it and allow the install ("Sumarg Staging" installs alongside production builds).
If you installed an earlier staging build, uninstall the old "Sumarg Staging" once before installing (the signing key switched from Expo cloud to the native Kotlin build).
The iPhone app comes through TestFlight once the Apple organization account is active; ask for a screen recording until
then.

In the app, pick your role (`Parent · Student · Crew · Office`) at the top of the sign-in screen and enter institution
code **`demo`** (K-12 school) or **`demo-uni`** (university):

| Role & institution | Mobile number | With |
|---|---|---|
| **Parent** (`demo` or `demo-uni`) | `9100000001`, `9100000002`, `9100000005`, `9100000006`, … (siblings share parents) | one-time code: ask Shubham during the demo (staging sends no real SMS; up to 5 Previa testers on the WhatsApp allowlist get it on WhatsApp, docs/02 A43) |
| **Student** (`demo-uni` university) | `9200000001` – `9200000032` (e.g. `Student-1` on `9200000001`) | one-time code: ask Shubham during the demo |
| **Crew — Driver** (`demo`: Bus 1–4; `demo-uni`: Shuttle 1–2) | `9800000101` – `9800000104` (`demo-uni`: `101`–`102`) | the demo PIN |
| **Crew — Attendant** (`demo`: Bus 1–4; `demo-uni`: Shuttle 1–2) | `9800000201` – `9800000204` (`demo-uni`: `201`–`202`) | the demo PIN |
| **Office** (`demo` or `demo-uni`) | `9800000001` – `9800000004` | the demo password |

**What you will see:** interactive command-center dashboard (trip & rider accountability rings, 30-min IST boarding
cadence, empty-bus sweep & 4-antenna unit health, 1-click alert triage, and docked **OpenStreetMap** live fleet map),
`62% / 38%` Master-Detail split inspectors across Live, Trips, Fleet, Routes (interactive OpenStreetMap stop editor)
and Students, and on mobile the live-ticking IST Digital Campus Bus Pass, Hero Live Ride Card, live OpenStreetMap
`"Track the bus"` view (Parent & Student), Journey Stepper, absences, alerts, incidents, parent requests and
announcements.

**What is switched off in Phase 1**, matching the first live Rev R installations: student boarding photos (Rev R units
have no camera) and SOS. Live bus maps & ETA are switched **on** for `demo` and `demo-uni` in staging using active
simulated buses; on a real campus they turn on once its AIS-140 GPS tracker feed is connected. Push notifications are
off in the staging APK.

**Availability:** the staging server runs on Shubham's laptop through a Cloudflare Tunnel; if a page does not load, it
is asleep — message Shubham.
