# Sumarg Boarding Unit Rev R — Hardware Specification (Build B)

| Field | Value |
|---|---|
| **Status** | Draft — awaiting PCB supplier design files & quote (`docs/09 V27, V35`; `M8R.7`) |
| **Target build** | **Build B** (door + 3 cabin antennas, **₹5,160 / unit before GST**; 32 units for KSV ≈ ₹1,65,120) |
| **Decisions** | `docs/12-hardware.md §0`, `docs/02 A33–A35`, `docs/09 V20/V27/V28/V30/V35` |
| **Bench rig parity** | `hardware/rev-r-rig/README.md` & `hardware/rev-r-rig/parts.csv` (same R1 GPIOs) |
| **PCB target** | 100 × 70 mm, 2-layer, ENIG finish, 50 Ω coplanar RF lines ≤ 25 mm |
| **BOM** | `hardware/rev-r/bom.csv` (candidate MPNs; supplier confirms datasheets & stock) |
| **CAD / toolchain** | KiCad 10.0.x preferred (`hardware/scripts/export.sh`); non-KiCad supplier handoff accepted per `docs/09 V35` (see §6) |
| **Explicitly excluded** | **No GNSS, no camera, no SD card, no SOS buttons, no 13.56 MHz reader, no backup cell / 18650** |

> **Spend & safety gates:** All MPNs and prices in `bom.csv` are **candidates / estimates** awaiting supplier quote and datasheet verification. Shubham approves every spend and hardware gate. Never flash or burn eFuses from an agent; never read or edit `.kicad_*` sources (`AGENTS.md` Invariant 8).

---

## 1. Purpose & Non-Goals

Rev R is Sumarg's tapless UHF boarding unit for school buses (`A33`). Students carry passive ISO 18000-63 (EPC Gen2) UHF PVC cards (`Impinj M730/M750` or `NXP UCODE 8/9`, ₹25–40 each; optional 5 mm foam spacer +₹10–15) worn on a lanyard over the uniform.

- **What Rev R does:** Runs door watch at stops and cabin scans after stops (plus 2 & 10 min post-ignition empty-bus scans) across 4 time-shared UHF antennas (`D`, `C1–C3`), journals events in internal 8 MB flash (7-day ring), and uploads idempotently over LTE Cat-1 (`A7670C-LASS`) MQTT/TLS. The server reconciles door events with cabin scans (`docs/05 §3`).
- **What Rev R does NOT have:**
  - **No GNSS** — position, speed, and stop arrival come from the bus's existing AIS-140 tracker vendor API (`A34`).
  - **No SOS buttons** — Phase 1 drops SOS entirely (`SOS_ENABLED=false`).
  - **No camera** — zero boarding photos (`A33`, DPDP minimization).
  - **No SD card** — event journal lives in an internal flash partition on the N8 module (`A35`).
  - **No 13.56 MHz reader / display** — replaced by tapless UHF + door pod LED/button.
  - **No backup cell / Li-ion battery** — permanent `+BATT` supply handles post-ignition empty-bus scans.

---

## 2. Block Diagram

```text
  Bus +BATT (12/24 V perm.) ──F1 1.5A PTC──D1 SS56──D2 SMBJ40CA──┬── U3 LMR16030 (9–60 V → 5 V 3 A) ─┬── U5 AP2112K (3.3 V) ── U1 ESP32-S3-MINI-1-N8
                                                                 │                                   └── R300_EN (GPIO8) ── RD1 R300 (5 V, ~0.8 A)
                                                                 ├── U4 Buck (3.8 V 3 A, EN=GPIO11) ── C1 1000 µF + C2 100 µF ── LTE1 A7670C-LASS (VBAT)
                                                                 └── R_DIV (100k/10k 1%) ── VBUS_SENSE (GPIO1 ADC1)

  Bus ACC (ignition) ──4.7k / 1N4148── OC1 PC817 ── IGN_ON (GPIO2, RTC, LOW = on)

  U1 ESP32-S3-MINI-1-N8
   ├─ UART1 (GPIO17 TX / 18 RX) ──── RD1 R300 UHF Reader (865–867 MHz) ──50 Ω ≤25 mm── SW1 SP4T (≥+33 dBm, V1/V2 GPIO15/16)
   │                                                                                        ├─ SMA1 (D)  ── RG-58 ≤4.5 m ── 1 dBi door antenna
   │                                                                                        ├─ SMA2 (C1) ── RG-58 ≤4.5 m ── 1 dBi ceiling ~2.0 m
   │                                                                                        ├─ SMA3 (C2) ── RG-58 ≤4.5 m ── 1 dBi ceiling ~5.3 m
   │                                                                                        └─ SMA4 (C3) ── RG-58 ≤4.5 m ── 1 dBi ceiling ~8.6 m
   ├─ UART0 (GPIO43 TX / 44 RX) + DTR (12) + STATUS (14) ── 4× SN74LVC1T45 (3.3↔1.8 V) ── LTE1 A7670C-LASS ── nano-SIM + LTE antenna
   ├─ I²C (GPIO9 SDA / 13 SCL) + INT1 (GPIO7 RTC) ── U2 LIS3DH accelerometer
   ├─ Native USB (GPIO19 D− / 20 D+) ── USBLC6 ESD ── USB-C (logs/flash)
   ├─ Door pod (4 m locking 4-pin cable) ── DOOR_LED (GPIO5) + SCAN_BTN (GPIO4)
   └─ Other: BUZZER (GPIO6), LED_STAT (GPIO38) + PWR/MODEM LEDs, BOOT/RESET, TAMPER (GPIO39, non-RTC — see §4)
```

---

## 3. Electrical Requirements by Block

### 3.1 Brain — `ESP32-S3-MINI-1-N8`
- **Module:** `ESP32-S3-MINI-1-N8` (8 MB internal SPI flash, **no PSRAM**). Do **not** substitute `-N8U` or WROOM variants without updating enclosure/antenna notes.
- **Buses:** `UART0` → `A7670C` modem (via 1.8 V level shifters); `UART1` → `R300` UHF reader; native USB (`GPIO19/20` + `USBLC6` ESD) for logs and flashing.
- **Pin exclusions:** **Never use `GPIO26–32`** (internal SPI flash on N8); avoid `GPIO33–37` (octal PSRAM / N8 unused rule); keep strapping pins **`GPIO0, 3, 45, 46`** free of external inputs (`GPIO0` BOOT button only, with clean pull-up).
- **RAM budget note (`A35`):** Firmware config decoding and 7-day journal logic must fit internal SRAM without PSRAM.

### 3.2 UHF Reader — `R300`
- **Band & interface:** 865–867 MHz (India WPC licence-exempt band), `UART1` at 115200 baud, 5 V supply, single RF port.
- **Current & RF power:** ≈ 0.8 A while reading; output assumed **26 dBm** — **verify datasheet** before committing board fab (confirm exact module marking, India band region command, UART logic level 3.3 V vs 5 V, and whether an `EN` pin exists or a high-side load switch is required for `R300_EN` on `GPIO8`).
- **UART protection:** If `R300` TX is 5 V logic, fit a 10k / 20k divider into `GPIO18` and verify 3.3 V is a valid HIGH for `R300` RX.

### 3.3 Antenna Switch & 4 Antennas (Build B)
- **RF switch (`SW1`):** `SP4T`, rated **≥ +33 dBm** input at 866 MHz, control lines `RFSW_V1` (`GPIO15`) / `RFSW_V2` (`GPIO16`) accepting 3.3 V logic. Supplier must confirm truth table, insertion loss, isolation, and switching time from datasheet.
- **Non-negotiable RF safety:** Switch `V1/V2` **strictly between inventory rounds — never while `R300` transmits**. Never transmit into an open port (all 4 SMA ports loaded during bring-up).
- **PCB RF layout:** 50 Ω coplanar waveguide with ground (CPWG) traces **≤ 25 mm** from `R300` RF port → `SW1` common → 4 × SMA ports on 100 × 70 mm 2-layer ENIG PCB; solid continuous ground plane underneath with stitching vias.
- **Antennas & placement:** 4 × 1 dBi PCB antennas with rear reflector (`D` door; `C1–C3` ceiling at ≈ 2.0 m, 5.3 m, 8.6 m). `RG-58` coax leads **≤ 4.5 m** to SMA connectors. Unit box mounts mid-ceiling; `C1` just inside the door gives direction (`D → C1` = boarding). Pilot checks whether `C2` can be dropped (`docs/09 V20`).

### 3.4 4G Modem — `SIMCom A7670C-LASS`
- **Modem:** `A7670C-LASS` (LTE Cat-1 B1/B3/B5/B8/B40/B41, 2G GSM fallback 900/1800). Expected data ≈ 30 MB/month per bus.
- **Level shifting:** 1.8 V domain on `TXD`, `RXD`, `DTR`, and `STATUS` translated via **4 × `SN74LVC1T45`** (`B`-side powered from modem `VDD_EXT` 1.8 V). Never feed 1.8 V directly into ESP32-S3 inputs or 3.3 V directly into modem pins.
- **Dedicated power rail:** Own **3.8 V, 3 A buck** enabled by `LTE_PWR_EN` (`GPIO11`, 100k pull-down so modem stays off during reset/boot), with **`1000 µF + 100 µF` low-ESR bulk capacitors** directly at `VBAT` (≥ 10 V rating) to absorb ≈ 2 A transmit bursts.
- **Control:** `LTE_PWRKEY` (`GPIO10`) via NPN pull-down driver (verify pulse width & polarity in supplier R1 schematic).
- **SIM & antenna:** Nano-SIM push-push holder (M2M SIM ≈ ₹150/month, school-paid, outside unit BOM); LTE antenna connector (SMA bulkhead or u.FL pigtail with strain relief).
- **Future cost-out note:** Ask the bus's AIS-140 tracker vendor once whether their tracker can forward serial messages; if yes, `A7670C` + SIM (≈ ₹930/unit, ≈ ₹54,000/yr) could be dropped in a future revision (`docs/12 §0`).

### 3.5 Motion & Ignition
- **Accelerometer (`U2`):** `LIS3DH` on I²C (`GPIO9` SDA / `GPIO13` SCL, pull-ups sized for 3.3 V, `SDO` → GND = `0x18`), `INT1` routed to `ACC_INT` (`GPIO7`, RTC wake). Detects stopped/moving without GPS.
- **Ignition sense (`OC1`):** Bus `ACC` line through `4.7k` resistor + reverse `1N4148` across **`PC817` optocoupler** LED, transistor side pulling `IGN_ON` (`GPIO2`, RTC wake, 10k pull-up to 3.3 V) **LOW when ignition is ON**. Keep ≥ 2 mm creepage across the optocoupler barrier.

### 3.6 Door Pod (4 m Cable)
- Remote small housing near the door on a **4 m 4-core cable** with a **locking 4-pin PCB connector**.
- **Green LED (`DOOR_LED`, `GPIO5`):** Pulses on each newly detected card (drive via NPN sinking/current-limiting stage suitable for 4 m cable capacitance and drop).
- **Push button (`SCAN_BTN`, `GPIO4`):** Momentary normally-open switch to GND with 10k pull-up, 100 nF debounce, and TVS/ESD protection on the connector pin — forces an immediate cabin scan.

### 3.7 Automotive Power Front-End (12 V & 24 V Buses)
- **Permanent `+BATT`:** Required so the unit stays powered for the 2 min and 10 min post-ignition empty-bus scans after `ACC` turns off.
- **Protection chain (in strict layout order):** Locking `+BATT` connector → **`1.5 A PTC` resettable fuse** (≥ 60 V rating) → **`SS56` Schottky reverse-polarity diode** (60 V, 5 A) → **`SMBJ40CA` bidirectional TVS** (40 V standoff, above 32 V jump-start; confirm clamp below `LMR16030` 60 V abs max and `U4` buck abs max!) → bulk/filter caps (voltage rating **≥ 2× working** on 24 V buses → ≥ 50 V / 63 V X7R).
- **Regulators:**
  - `U3`: **`LMR16030`** (9–60 V input → **5 V, 3 A** output) feeding `R300` (≈ 0.8 A reading) and `U5`.
  - `U5`: **`AP2112K-3.3`** (5 V → **3.3 V, 600 mA** LDO) feeding `ESP32-S3-MINI-1-N8`, `LIS3DH`, and pull-ups.
  - `U4`: Dedicated **3.8 V, 3 A buck** (rated ≥ 60 V in on 24 V buses, EN controlled by `LTE_PWR_EN`) feeding `A7670C`.
- **Battery voltage sense:** `VBUS_SENSE` (`GPIO1`, `ADC1_CH0`) via `100k / 10k` 1% divider + 100 nF cap after `D1` (24 V → ≈ 2.18 V; 36 V → ≈ 3.27 V — verify clamping diode or ratio so 40 V+ TVS clamp never exceeds 3.3 V at `GPIO1`).

### 3.8 Other Peripherals
- **Buzzer (`BUZZER`, `GPIO6`):** 5 V active buzzer with NPN driver and flyback diode.
- **LEDs (3 total):** `LED_STAT` (`GPIO38`, firmware-controlled), power rail indicator LED, and modem `NETLIGHT`/status LED.
- **Buttons:** `BOOT` (`GPIO0`) and `RESET` (`EN`) tactile switches.
- **Lid tamper (`TAMPER`, `GPIO39`):** Microswitch to GND + 10k pull-up (confirm NO vs NC polarity in supplier R1 schematic).
  > **⚠ Design Flag — `GPIO39` is non-RTC:** On ESP32-S3, RTC deep-sleep wake inputs are **`GPIO0–21` only**. `GPIO39` **cannot wake the MCU from deep sleep**. Acceptable if tamper is only polled while awake; otherwise reassign to a free RTC GPIO (e.g. during schematic gate **`M8R.7`**).
- **USB-C:** Native USB (`GPIO19/20`) protected by `USBLC6` ESD array for macOS flashing and serial logs. Note: no FTDI/CP2102 bridge needed on the Rev R PCB.

---

## 4. Connectors Table

| Ref | Interface | Pins / Signals | Rating / Type | Notes |
|---|---|---|---|---|
| `J1` | Vehicle harness | 3-pin: `+BATT`, `GND`, `ACC` | Locking automotive (≥ 2× max current, ≥ 60 V) | Permanent `+BATT` + switched `ACC` |
| `J2` | Door pod | 4-pin: `DOOR_LED`, `SCAN_BTN`, `3V3`, `GND` | Locking header (e.g. JST-XH/GH or Molex equiv.) | 4 m cable; ESD + series R on PCB |
| `J_RF1–4` | UHF antennas `D, C1, C2, C3` | 4 × RF coax (50 Ω) | SMA bulkhead / PCB edge (≥ 2 W) | Labelled `D`, `C1`, `C2`, `C3` on silkscreen |
| `J_LTE` | LTE Cat-1 antenna | 1 × RF coax (50 Ω) | SMA bulkhead or u.FL (+ strain-relieved pigtail) | Away from buck inductor & UHF lines |
| `J_USB` | Logs / flashing | USB-C (`D−`, `D+`, `GND`, `CC` 5.1k) | Standard USB-C receptacle + `USBLC6` | No external UART bridge; DFU/native CDC |
| `SIM1` | M2M SIM | Nano-SIM (4FF) | Push-push latching holder | Accessible inside lid; ESD optional |
| `TP1–TPn` | Test points / debug | `3V3`, `5V`, `3V8`, `GND`, `IGN_ON`, `R300_TX/RX`, `LTE_TX/RX`, `RFSW_V1/V2`, `VBUS_SENSE`, `EN/IO0` | 1 mm SMD pads (labeled on silkscreen) | Reachable with board in enclosure base |

---

## 5. Schematic R1 Candidate Pin Table

> **⚠ UNVERIFIED — DO NOT copy into `firmware/include/board_pins.h` until measured at bench (`AGENTS.md` Invariant 8, `M8R.21`).**
> Source: `docs/12-hardware.md §0` & `hardware/rev-r-rig/README.md`. All 22 signal groups (23 individual GPIOs) are listed below.

| Net (`board_pins.h` name) | ESP32-S3 GPIO | Domain / Rule | Dir | Function & Notes |
|---|---|---|---|---|
| `VBUS_SENSE` | `GPIO1` | ADC1 (`1–10`) ✓, RTC ✓ | In (analog) | `100k/10k` divider after `D1` (24 V → ≈ 2.2 V) — verify clamp at TVS peak |
| `IGN_ON` | `GPIO2` | RTC (`0–21`) ✓ | In | `PC817` optocoupler collector + 10k pull-up (**LOW = ignition ON**) |
| `SCAN_BTN` | `GPIO4` | RTC (`0–21`) ✓ | In | Door pod push button (LOW = pressed), 10k pull-up, 100 nF, ESD |
| `DOOR_LED` | `GPIO5` | RTC (`0–21`) ✓ | Out | Door pod green LED (HIGH = on; driver stage for 4 m cable) |
| `BUZZER` | `GPIO6` | RTC (`0–21`) ✓ | Out | 5 V active buzzer via NPN + flyback (HIGH = on) |
| `ACC_INT` | `GPIO7` | RTC (`0–21`) ✓ | In | `LIS3DH` `INT1` motion wake interrupt |
| `R300_EN` | `GPIO8` | RTC (`0–21`) ✓ | Out | `R300` enable pin or 5 V high-side load switch (confirm polarity) |
| `I2C_SDA` | `GPIO9` | RTC (`0–21`) ✓ | I/O | `LIS3DH` I²C data (`0x18`, `SDO` → GND) |
| `LTE_PWRKEY` | `GPIO10` | RTC (`0–21`) ✓ | Out | `A7670C` PWRKEY via NPN pull-down (confirm pulse timing) |
| `LTE_PWR_EN` | `GPIO11` | RTC (`0–21`) ✓ | Out | 3.8 V 3 A buck EN (HIGH = on, 100k pull-down) |
| `LTE_DTR` | `GPIO12` | RTC (`0–21`) ✓ | Out | `SN74LVC1T45` A→B (3.3 V → 1.8 V) → modem `DTR` |
| `I2C_SCL` | `GPIO13` | RTC (`0–21`) ✓ | Out | `LIS3DH` I²C clock |
| `LTE_STATUS` | `GPIO14` | RTC (`0–21`) ✓ | In | Modem `STATUS` → `SN74LVC1T45` B→A (1.8 V → 3.3 V) |
| `RFSW_V1` | `GPIO15` | RTC (`0–21`) ✓ | Out | `SP4T` control bit 1 (switch only between inventory rounds) |
| `RFSW_V2` | `GPIO16` | RTC (`0–21`) ✓ | Out | `SP4T` control bit 2 (verify truth table & logic threshold) |
| `R300_RX` (`U1TXD`) | `GPIO17` | RTC (`0–21`) ✓ | Out | ESP32-S3 TX → `R300` RX (115200 baud) |
| `R300_TX` (`U1RXD`) | `GPIO18` | RTC (`0–21`) ✓ | In | `R300` TX → ESP32-S3 RX (divider if R300 is 5 V UART) |
| `USB_DM` | `GPIO19` | Native USB | I/O | USB-C `D−` via `USBLC6` ESD |
| `USB_DP` | `GPIO20` | Native USB | I/O | USB-C `D+` via `USBLC6` ESD |
| `LED_STAT` | `GPIO38` | Non-RTC | Out | Board status LED + 330 Ω |
| `TAMPER` | `GPIO39` | **⚠ Non-RTC** | In | Lid microswitch + 10k pull-up — **cannot wake from deep sleep**; read while awake or raise at `M8R.7` |
| `LTE_TXD` (`U0TXD`) | `GPIO43` | UART0 | Out | ESP32-S3 TX → `SN74LVC1T45` → modem `RXD` |
| `LTE_RXD` (`U0RXD`) | `GPIO44` | UART0 | In | Modem `TXD` → `SN74LVC1T45` → ESP32-S3 RX |

**Pin hygiene summary:** Strapping pins `GPIO0, 3, 45, 46` free of external inputs (`GPIO0` = `BOOT` button only) · Internal SPI flash **`GPIO26–32` unused** · `GPIO33–37` unused · Analog only on `ADC1` (`GPIO1`) · Wake nets `IGN_ON` (`2`) and `ACC_INT` (`7`) on RTC (`0–21`); `TAMPER` (`39`) flagged non-RTC above.

---

## 6. PCB Supplier Deliverable & Review Checklist (`docs/09 V35`)

Previa's PCB supplier is designing Rev R from the Rev R sheets (`V27`). Previa must receive editable design files or complete review deliverables before fabrication approval (`M8R.7`):

- **Path A — Supplier delivers KiCad 10.0.x project (preferred):**
  1. Run `bash hardware/scripts/export.sh hardware/rev-r/<project>` (human or CI with `kicad-cli`).
  2. Review sanitized exports only (never `.kicad_*`): `out/erc.json`, `out/erc-errors.json`, `out/drc.json`, `out/drc-errors.json`, `out/netlist-summary.txt`, `out/pins.txt`, `out/bom.csv`, `out/schematic.pdf`, `out/gerbers.zip`, `out/placement.csv`, `out/board.step`.
- **Path B — Supplier uses non-KiCad CAD (Altium / EasyEDA / Eagle / OrCAD):**
  Require all of the following deliverables before `/hw-design-review` can clear `M8R.7`:
  1. Full **schematic PDF** (searchable vector, title block with rev/date, readable power/RF sheets).
  2. **BOM CSV** with `Ref, Qty, Value/Spec, MPN, Manufacturer, Package/Footprint, Supplier PN, DNP, Alt MPN` (no generic parts without voltage/tolerance/package).
  3. **Gerbers + Excellon drill** (zipped) + layer stackup PDF explicitly defining **50 Ω CPWG** dimensions on 2-layer ENIG (`FR-4` dielectric thickness, copper weight, trace width & gap).
  4. **Pick-and-place / Centroid CSV** (both sides, mm).
  5. **3D STEP** model (populated, confirming SMA, USB-C, SIM, `R300`, `A7670C`, and enclosure lid clearance).
  6. **Netlist / MCU pin-mapping table** (exported ASCII/XML/CSV showing every `ESP32-S3-MINI-1-N8` pin → net name → direction → voltage domain) so pin rules (`GPIO26–32`, strapping `0/3/45/46`, `ADC1`, RTC wake) are audited line-by-line.
  7. Supplier **ERC & DRC reports** (zero unwaived errors; every waiver commented).
- **Ownership & IP confirmation (`V35`):** Confirm in writing that Previa owns all native CAD source files, Gerbers, BOM, and firmware integration assets prior to PO release.
- **Quotes:** Collect **2–3 supplier quotes** for the 32-unit KSV batch (`R300`, `A7670C`, `SP4T`, PCB + SMT assembly + harnesses/antennas), plus first-article batch qty (e.g. 5–10 units) for the 2-bus pilot.

---

## 7. Power States & Pilot Acceptance (`docs/12 §0`, `docs/09 V20/V30`)

### 7.1 Expected Power States
| State | Active Blocks | Notes |
|---|---|---|
| Active door watch / boarding | `ESP32-S3`, `R300` (~0.8 A reading), `SP4T`, `A7670C` idle/TX, `LIS3DH`, door LED | Peak load ≈ 5 V ~1 A + 3.8 V ~2 A GSM/LTE burst |
| Cabin scan (12 s post-stop) | `ESP32-S3`, `R300` sequencing `D/C1/C2/C3` between rounds, `A7670C` TX summary | Switch `V1/V2` strictly off-TX |
| Post-ignition empty-bus scans | Permanent `+BATT` stays live for **2 min** and **10 min** scans after `IGN_ON` goes high (off) | Unit logs confirmed-empty vs missing scan |
| Parked / deep sleep | `ESP32-S3` deep sleep, `R300_EN` off, `LTE_PWR_EN` off, `LIS3DH` + `PC817` live | Target quiescent drain ≤ 10 mA @ 12 V (confirm on bench; record `U3`/`U4`/`U5` IQ) |

### 7.2 Pilot Acceptance (2 KSV Buses: 1 × 12 V, 1 × 24 V · 2 Weeks · Real Cards)
1. **Rush test:** 35 students boarding at once vs manual head count.
2. **Seat-row hit rate:** Read rate per row (lanyard vs bag; with and without 5 mm foam spacer); target **`≤ 1 miss in 50` per scan** (`docs/09 V20`).
3. **False alights:** Wrong "got off" events per day.
4. **Outside bleed:** Students outside the bus read by mistake (**target = zero at 20 dBm**).
5. **Antenna count:** Confirm whether ceiling antenna **`C2`** can be dropped.
6. **Cabin 4G signal:** `CSQ` / RSRP stability across full route.
7. **Monthly data:** Measure actual bytes/month (**≈ 30 MB expected**).
