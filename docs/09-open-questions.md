# 09 — Open questions

Defaults are what the code does until someone answers. ⚠ = blocks a milestone.

## Previa (product and business)
| # | Question | Default | Ref | Answer |
|---|---|---|---|---|
| V1 | Product name and URL | Sumarg at `sumarg.previasoftwares.com` | 01 §0 | Name chosen 20 Nov: **Sumarg** (Kundli + numerology, docs/01 §0). Trademark search (classes 9, 42) before store registration |
| V2 | ⚠ Price per student per year, GST included? | ₹1,000 incl. GST; min 20 students per bus | 10 §3 | |
| V3 | Agent commission: first package only, or every renewal? Rate 35/40/45 %? | every renewal, 40 % | 10 §5 | "Every renewal" — 20 Nov. Rate still to confirm per agent |
| V4 | Hardware: included in the price (Previa owns units) or sold to schools? | included | 05 §11 | |
| V5 | Billing: annual in advance, or 2 instalments? | annual | 05 §11 | |
| V6 | Bus unit: add-on now, AIS-140 later | add-on now, AIS-140-ready design | 02 A29 | "Either 1 or 2" — 19 Nov. **Superseded by A34 (2026-12-18):** the bus's own tracker stays and gives position |
| V7 | Attendance method | RFID tap + photo | 02 A9 | RFID + photo — 19 Nov. **Superseded by A33 (2026-12-18):** tapless UHF, no photos |
| V8 | Mobile apps | One Expo app | 02 A2 | One cross-platform app — 19 Nov |
| V9 | SMS gateway for parent OTP (needs DLT entity + template registration) | MSG91; DLT on Jio TrueConnect | 15 §5 | "Need that as well" — 20 Nov: register (docs/15 R7–R9) |
| V10 | Same shared VPS as Cargo for launch? | yes, separate compose project | 06 §1 | **No — 2026-12-18:** production on Previa's in-house edge server with Docker; staging on Shubham's MacBook for now, later a Hostinger KVM 1 VPS (02 A37, V36) |
| V11 | If an agent stops working with Previa, do renewal commissions for their schools continue? | stop new rows; pay rows already due | 10 §5 | |
| V12 | Firebase, Apple and Google developer accounts | organization accounts (D-U-N-S) | 15 §2–§4 | "Need to register and prepare" — 20 Nov |
| V13 | Admin on its own host (`admin.sumarg.previasoftwares.com`, behind Cloudflare Access) instead of `/admin` on the portal host? Same host means a script injected into the school portal (an unescaped school-entered value) runs with a signed-in admin's cookies; passkeys protect only the sign-in | `/admin` on the portal host (A24) until decided; passkey RP ID is the bare portal host, so a move to `admin.<host>` keeps every passkey (no re-enrolment) | 02 A24, 07 S6 | |
| V15 | Block a driver with no active crew record / an expired licence — when assigned to a route (M2.1), or when a trip starts (M3)? Or only flag it on the portal? | flag only (Fleet → Crew "no record" / expiry badges) until decided | 05 §2 | |
| V14 | Who is told when the api logs an `alert=…` line (first one: `admin_ceremonies_full`) or `platform_audit_log` gets `passkey.clone_refused`? Nothing watches logs yet | log line + runbook row only (06 §9); a human finds it when reading logs | 06 §9 | |
| V16 | Per-parent notification toggles (boarded, alighted, approaching, …) in the app's settings, on top of the school's switches? Needs a schema change and every push path to honour it | no: school-wide `tenant_settings.notify_*` only; the app's settings are language only | 04 parent, 05 §6 | Deferred — 17 Dec (M5.1 split) |
| V17 | Who is KSV's bus tracker vendor, and what does their API give (auth, positions per bus, update rate, stop arrival, history, rate limits, push or poll, cost)? | Rev R ships without location: no live map, ETA or stop names until the API is live | 02 A34, 08 M8R.1 | 2026-12-18: the API for GPS is expected soon; no SOS from it (Phase 1 has no SOS) |
| V18 | Can the vendor's AIS-140 tracker forward our serial messages (some take an RS-232 RFID reader for driver ID)? | no: the unit keeps its own A7670C 4G and SIM | 12 §0 | |
| V19 | UHF cards: supplier, inlay (M730/M750 or UCODE 8/9), printing, foam holder or not; which UHF USB desk reader the school uses to issue cards | lanyard PVC card, no holder until the pilot; desk reader to be chosen | 12 §0, 08 M8R.5 | |
| V20 | Rev R pilot results: does build B read well enough (≤ 1 miss in 50 per scan), can C2 be dropped, data per month? | build B, 4 antennas | 12 §0, 08 M8R.8 | |
| V21 | Rev R trips: what starts and ends a trip with no GNSS (`geo` rule) and no trip button — the driver app only, or also the unit (ignition/motion)? When does the nightly auto-end put the end without fixes? | driver app + school override; unit `TRIP_*` kept in v1 but Rev R sends none; auto-end at the start (no moving fix) | 05 §1, 08 M8R.16 | 2026-12-18: three ways — the driver (app), an admin (portal), or automatically if nobody starts it. Open: what triggers the automatic start (V37) |
| V22 | "Not on the bus" (05 §3 last row): when is "never seen" judged — from-school at the first moving scan after leaving campus, to-school at arrival? Are children marked absent left out? One alert per trip or per child? | not built (M8R.14 parked) | 05 §3, 08 M8R.14 | 2026-12-18, to-school: a student not found on any of the school's buses by the time the bus reaches the campus is marked not boarded (absent) and the admins are notified (08 M8R.14). From-school (2026-12-18): judged after three scans — at boarding, after most (more than half) have boarded, and when the bus leaves the campus |
| V23 | Keep the `not_dropped` alert (board without alight at a from-school trip's end) on Rev R next to the empty-bus "left on the bus" alert? | kept as built (M4.3b) | 05 §3 | |
| V24 | `arrived_school` on Rev R before the vendor's GPS: the geofence needs a position, so no push is sent. Keep it off until M8R.2, or send it on the driver's trip end? | no push until vendor positions (rule as built) | 05 §6, 02 A34 | |
| V25 | "Left on the bus" alert (M8R.13): severity; who gets it when the trip has no attendant; how the transport desk is reached when staff can't sign in to the app (portal only today — M4.5 open item): SMS (DLT template), staff app sign-in, or portal only? | portal + push to the trip's attendant | 05 §3, §7, 08 M8R.13 | 2026-12-18: staff get app pushes and portal notifications (02 A36; 08 M8R.27, M8R.28). Built in M8R.13: high; the trip's attendant, else its driver, plus the desk; one alert per ignition-off (2026-12-22) |
| V26 | Old 13.56 MHz card ids (hex 8–20): keep them valid next to UHF EPC ids, or refuse new ones once M8R.5 ships? | both valid (no school has cards yet; the simulator and host tests use the old ones) | 08 M8R.5 | 2026-12-21 (M8R.5): "hex 8–20" means the three UID lengths 8/14/20; `rfid_cards` takes exactly 8/14/20/24/32, as the unit (human decision) |
| V27 | Who draws the Rev R board in KiCad (H9 was for SB-C1)? Fixed price, Previa owns the files? Budget? | none yet: M8R.7 parked | 12 §0, 08 M8R.7 | 2026-12-18: Previa's PCB supplier designs the board from the Rev R sheets and quotes the budget |
| V28 | Build a wired Rev R bench rig (dev board + R300 + SP4T + A7670C + LIS3DH) so firmware runs on hardware before the PCB? Who orders, what budget? | no rig: driver work waits for the first boards | 08 M8R.20 | Yes — 2026-12-18 |
| V29 | Vendor positions: poll from the worker (invariant 9 as written) or accept a webhook (an inbound endpoint; needs an ADR)? Where stop detection and fix alerts run for vendor positions (today ingest runs them on unit fixes) | decided when the API docs arrive (M8R.1); M8R.2 parked | 02 A34, 08 M8R.2 | 2026-12-18: poll from the worker on a schedule — every few minutes and when a unit reports a stop (vendor docs still awaited) |
| V30 | Phase 1 acceptance for Rev R (docs/01 still says GNSS fix, every tap, SOS within 10 s): use the seven pilot checks in 12 §0 + the V20 threshold? | docs/01 left as is until answered | 01, 12 §0 | 2026-12-18: all of it — the seven pilot checks in 12 §0 + the V20 threshold |
| V31 | Cards never read on any scan (05 §3 "listed daily for the attendant"): shown when and where — crew app after the trip ends, next morning, portal too? | not built (M8R.15 parked) | 05 §3, 08 M8R.15 | |
| V32 | ⚠ Edge server reachability: does the office line have a static public IP, and can 443 and 8883 be forwarded to the server? Units on 4G need raw MQTT/TLS on :8883, which Cloudflare's free proxy and Tunnel don't carry | none: M9.1 parked | 02 A37, 06 §1 | Yes — 2026-12-18: static IP and port forwards set up on the server when it's bought |
| V33 | ⚠ Edge server resilience: UPS, a second internet line, and encrypted off-site backups (07 S14)? Units journal 7 days, so an outage loses no boardings, but parents and staff see nothing until it's back | none: M9.1 parked | 02 A37, 06 | Yes — 2026-12-18: Previa sets them up |
| V34 | Edge server spec: CPU (x86-64 or Arm), RAM, disk, OS, who has physical access | none: M9.1 parked | 02 A37 | 2026-12-18: Lenovo ThinkEdge SE100 (Intel Core Ultra 7 255H or Ultra 5 225H, x86-64; 2.1 L; up to 64 GB; M.2 NVMe boot + up to 2 data drives, no hardware RAID — mirror the data drives in software; two power adapters give 1+1) |
| V35 | Will the PCB supplier hand over the design files (schematic, layout, Gerbers, BOM — KiCad or another tool) for our review before fab, and does Previa own them (A31 assumes KiCad exports)? | review from whatever they send; M8R.7 parked | 02 A31, 08 M8R.7 | Yes — 2026-12-18: files expected within about a week |
| V36 | Staging host: an Oracle Cloud Always Free Arm VM (2 OCPU / 12 GB) running the same compose as production? Firebase Hosting serves only static files, and Supabase gives a database without a place for our Go services or MQTT and pauses idle free projects after a week. Oracle may reclaim an Always Free VM that stays under 20 % CPU, network and memory for 7 days: keep the demo stack's memory above that, or move the account to pay-as-you-go (check Oracle's current terms) | Oracle VM (08 M11.1) | 02 A37 | Oracle Cloud Always Free chosen 2026-12-18, but its sign-up failed at the card check; **changed 2026-12-18 to a cheap paid VPS: Hostinger KVM 1, India (1 vCPU / 4 GB / 50 GB NVMe, ₹599 a month on a 24-month term before GST, renews ₹999)**. **For now (2026-12-18): Shubham's MacBook with Docker + a Cloudflare Tunnel** (no upfront cost); Hostinger later |
| V37 | Automatic trip start (V21): at the planned start time, a set number of minutes after it, or when the unit first reports moving / a door read in the trip window? And the nightly auto-end time without fixes | not built (M8R.26 parked); `late_start` alert at +10 min as today | 05 §1, 08 M8R.26 | 2026-12-18: when the bus's unit is reading cards and it's the planned time to leave. End (2026-12-18): when no cards are read in the bus and the driver app's phone GPS puts the bus back at the campus (08 M8R.29, M8R.30, 02 A38) |
| V38 | Staging demo: show only what Rev R schools get now (live map, ETA, photos and SOS hidden), or switch on the coming features with simulated buses, labelled as demo? | as production (hidden) | 08 M11.3 | 2026-12-18: exactly what production shows; simulated data is fine |
| V39 | Driver's phone position for the automatic trip end (M8R.30): only while the crew app is open on the trip, or also in the background (locked phone)? Background needs `expo-task-manager` (new dependency, `/add-dependency`), "always" location permission and the stores' background-location declarations | foreground only: a trip whose driver closed the app ends at 00:30 as today | 08 M8R.30, 07 §3, 15 | Background — 2026-12-18: works with the phone locked; "always allow" and precise location |

## Hardware and firmware
| # | Question | Default | Ref | Answer |
|---|---|---|---|---|
| H1 | ⚠ Quotes for SB-C1 parts, PCB + assembly (10 and 100 units) and enclosure; assembler for batches | estimates in 12 §6 / `hardware/sb-c1/bom.csv` | 12 §6 | **Closed 2026-12-21 — superseded by A33:** SB-C1 dropped; Rev R quotes are M8R.7 (V27, V35) |
| H2 | KiCad source of an earlier board to start from | none exists — design from scratch: bench → SB-C1 carrier → SB-R1 | 12 | "We haven't prepared any KiCad … we need to" — 20 Nov |
| H3 | GNSS: NavIC module on R1 (AIS-140-ready) or the cheaper module first? | NavIC-capable | 12 §1 | **Closed 2026-12-21 — superseded by A33/A34:** Rev R has no GNSS; position comes from the bus's tracker |
| H4 | AIS-140 certification budget/timeline from ICAT/ARAI | Phase 3 | 12 §6 | |
| H5 | IoT SIM provider and plan (250 MB/month, pooled) | Airtel/Jio/Vi IoT, ≤ ₹150/month; requirements in docs/15 §6 | 15 §6 | "We can buy that" — 20 Nov. Provider still to pick |
| H6 | Card type: MIFARE Classic 1K printed ID cards now, NTAG 424 DNA in Phase 2? | yes | 07 §2 | **Superseded by A33 (2026-12-18):** UHF EPC cards — see V19 |
| H7 | Where is the firmware signing key kept (token/air-gapped laptop) and who signs? | founder + one backup | 14 §9 | |
| H8 | ⚠ Compliance: WPC ETA, MTCTE ("tracking device"), M2MSP registration, EPR — what applies and by when? | consultant before paid installs at scale; M2MSP first (blocks SIMs) | `hardware/compliance.md` | |
| H9 | ⚠ Who designs SB-C1 in KiCad: in-house engineer or contracted designer? Budget? | contracted designer, fixed price, Previa owns the files; ₹1.5–3 lakh incl. first boards | `hardware/README.md`, 10 §1 | **Closed 2026-12-21 — superseded by A33:** the PCB supplier designs Rev R from the Rev R sheets (V27, V35) |
| H10 | Heat gate: does the Waveshare charger stop charging above 45 °C? | ship SB-C1 without the 18650 until proven | 12 §5 | **Closed 2026-12-21 — superseded by A33:** Rev R has no backup cell or charger |

## Per school (collected during onboarding — `onboarding/school-checklist.md`)
No pilot school yet (20 Nov): every school goes through the same pipeline (`onboarding/README.md`); these are the
questions each one answers. The first school gets extra hypercare (plan M9.7).
| # | Question | Default | Ref | Answer |
|---|---|---|---|---|
| C1 | School name, code, campuses, board, GSTIN | — | onboarding/01 | per school |
| C2 | Buses: count, reg nos, existing AIS-140 tracker vendor, power (12/24 V) | bus survey | onboarding/03 | per school |
| C3 | Routes and stops, timings, half-days | `routes_stops.csv` or route survey | onboarding/02 | per school |
| C4 | Students with admission no, class, stop, guardians' mobiles | `students_guardians.csv` | onboarding/02 | per school |
| C5 | Do they already issue RFID/ID cards? Card type? | print ours (UHF EPC since A33, V19; was MIFARE Classic 1K) | 12 §0 | per school |
| C6 | Attendants on buses? | yes where present | 05 §2 | per school |
| C7 | Languages for parents | en + gu | 05 §6 | per school |
| C8 | DPA signatory and privacy notice approval | — | 07 §3 | per school |
| C9 | Which schools first, and when? Go-live windows: start of the academic year or right after a long vacation | sign before, install during the break | onboarding/README | |

## Legal
| # | Question | Default | Ref | Answer |
|---|---|---|---|---|
| L1 | ⚠ Lawyer review: agreement + DPA templates, privacy notice, app store privacy labels | before M9.5 | 07 §3, onboarding/01 | |
| L2 | Photos of children: retention 30 days OK for schools/lawyer? | 30 days | 05 §9 | |
