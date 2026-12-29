# 03 — Route survey, bus survey and installation

## Route survey (for stops without a verified pin)
- Preferred: the transport manager places/adjusts pins in the portal map editor using the school's Google Maps
  links (Routes → Edit).
- Where the school has no reliable list: a **ride-along** with the driver app's survey mode (crew app → Route
  survey: press "Stop here" at each stop; the app records the GPS point and time) → the route and planned offsets come
  out of the ride; the transport manager names the stops after.

## Bus survey (one line per bus, in the installer app or a sheet)
| Field | Why |
|---|---|
| Reg no, label, seats | match `vehicles.csv` |
| Supply: 12 V or 24 V permanent `+BATT` and `ACC` ignition points; fuse box access | harness plan (docs/12 §8) |
| Mid-ceiling unit & 4 UHF antenna spots (`D` door + `C1–C3` ceiling at ~2, 5.3, 8.6 m, RG-58 ≤ 4.5 m) + 4 m door pod (LED + scan-now button) | tapless UHF coverage & cable lengths (docs/12 §0) |
| LTE antenna path on the dashboard glass | 4G signal |
| Existing AIS-140 tracker vendor AND tracker device ID per bus (do not touch its wiring) | M8R.2 live GPS feed (docs/02 A29) |
| Signal check with a phone on the same operator as the unit SIM (bars at depot and on route) | CSQ expectations |

## Installation day (per bus, ~60–90 min, installer pair)
1. Unit, harness, 4 UHF antennas (`D`, `C1–C3`), door pod (LED + scan-now button), LTE antenna, fuse, cable ties,
   labels; test UHF EPC card; `/admin → Units` open.
2. Mount the unit mid-ceiling; route the harness to permanent `+BATT` + `ACC` ignition through the 3 A inline fuse;
   ground to chassis.
3. Fit all 4 UHF antennas (`D` at the door + `C1–C3` along the ceiling at ~2, 5.3, 8.6 m, RG-58 ≤ 4.5 m), the 4 m door
   pod, and the LTE antenna on the glass; strain-relieve every cable. **Never power the R300 reader with an open RF
   port** — ensure all 4 UHF antennas are connected before powering on.
4. Power on → verify on **`/admin → Units`**: unit online, **all 4 UHF antennas fitted/healthy**, **a door read and a
   cabin scan seen** (using the test UHF card), **ignition on/off seen**, and **`CSQ ≥ 12`** → mark unit `installed`
   (docs/05 §13).
5. Leave the bus as found (do not disturb the existing AIS-140 tracker wiring); note anything unusual in the
   installation log.

## Sign-off
The transport manager signs the installation list (app: Units → Installed today) at the end of each day.
Spare units (1 per 15 buses) stay at the school's transport office, provisioned and allocated.
