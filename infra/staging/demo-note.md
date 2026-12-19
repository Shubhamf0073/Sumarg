# Sumarg demo — portal and apps

<!-- Shubham: after each new `eas build --profile staging --platform android`, replace the APK link; then copy everything below the line into the message you share. Send the
     password and PIN in a separate message to the same people only (`grep ^DEMO_` on `infra/staging/.env` on the Mac; never paste that output into git or a group chat).
     Never write them into this file: it is in git. -->

---

**Sumarg** is Previa Softwares' school-transport product. Every bus gets a boarding unit. The unit sees each student
get on and off and checks the cabin after every stop. Schools see it in a web portal, and parents and bus crew in one
phone app. This is a **demo with made-up data**: one school (code `demo`), 4 buses, 8 routes and 64 students. Every
name is a label such as "Student-7" or "Parent A of Student-7". Nothing here reaches a real child or parent.

**School portal:** https://staging-sumarg.previasoftwares.com (school code `demo`)

| Sign in as | Mobile number | With |
|---|---|---|
| Owner | 9800000001 | the demo password |
| Admin | 9800000002 | the demo password |
| Transport Manager, Bopal campus | 9800000003 | the demo password |
| Transport Manager, Satellite campus | 9800000004 | the demo password |

**Phone app (Android):** https://expo.dev/accounts/previasoftwares-in/projects/sumarg/builds/bd8e6f14-88f3-439e-a7eb-b1d93ec6330b
Open the link on the phone, download it and allow the install. The demo app is called "Sumarg Staging" and installs
next to the real app, if you have that too. The iPhone app comes through TestFlight later. Until then, ask for a screen
recording.

In the app, enter school code `demo`. Drivers and attendants tap **"Driver or attendant? Sign in with your PIN"**
at the bottom of the first screen. The first screen itself is the parent sign-in, which uses a one-time code.

| Sign in as | Mobile number | With |
|---|---|---|
| Driver of Bus 1–4 | 9800000101 – 9800000104 | the demo PIN |
| Attendant of Bus 1–4 | 9800000201 – 9800000204 | the demo PIN |
| Parent (e.g. Parent A of Student-1) | 9100000001, 9100000002, 9100000005, 9100000006, 9100000007, … (brothers and sisters share parents, so some numbers are skipped) | a one-time code: ask Shubham during the demo (the demo sends no SMS) |

**What you will see:** routes and stops, today's and past trips, who got on and off the bus, absences,
alerts, incidents, parent requests and announcements. While the demo is up, simulated buses run the routes on weekday mornings and afternoons.

**What is not in this version yet**, as for the first schools: the live bus map, arrival times, boarding photos and
SOS. The live map comes once the bus's GPS tracker is connected. Push notifications are off in the demo app.

**Availability:** the demo server runs on a laptop for now. If a page does not load, it is switched off, so message
Shubham.
