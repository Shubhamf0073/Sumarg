# Rev R Schematic Review Checklist

Run before the Rev R schematic gate (`M8R.7`). `/hw-design-review` checks items marked **(auto)** from KiCad exports
(`hardware/scripts/export.sh`) or non-KiCad supplier deliverables (`docs/09 V35`) and lists the rest for Shubham.

## Completeness & Retired-Part Rejection
- [ ] Every active Rev R block from `hardware/rev-r/SPEC.md` & `docs/12 §0` is present: `ESP32-S3-MINI-1-N8`, `R300` UHF reader, `SP4T` RF switch + 4 SMA ports, `A7670C-LASS` + nano-SIM + 1.8 V translators, `LIS3DH`, `PC817` ignition opto, door pod header, automotive power front-end, buzzer, 3 LEDs, BOOT/RESET, tamper switch, USB-C + ESD **(auto: block list)**
- [ ] **Zero retired parts present**: no GNSS module/antenna, no camera/FPC, no microSD slot, no 13.56 MHz (`PN532`/`RC522`) reader, no SOS buttons/key switch, no 18650/backup cell, no Waveshare dev board header **(auto)**
- [ ] Every symbol/BOM line carries MPN, Manufacturer, supplier/LCSC PN, package, voltage/tolerance (no generic "R"/"C") **(auto)**
- [ ] ERC clean, or every waiver explicitly commented in supplier report **(auto)**
- [ ] Supplier handoff (`docs/09 V35`): editable CAD files (KiCad 10 preferred) or full non-KiCad pack (vector schematic PDF, BOM CSV, netlist/pin-map table, ERC report) + written IP ownership confirmation

## Power & Automotive Front-End (12 V & 24 V Buses)
- [ ] Permanent `+BATT` input chain order: locking connector → `1.5 A PTC` (≥ 60 V) → `SS56` reverse-polarity Schottky → `SMBJ40CA` bidirectional TVS → bucks
- [ ] `SMBJ40CA` standoff > 32 V jump-start; peak clamp voltage strictly below abs max of `LMR16030` (60 V), `U4` (3.8 V modem buck), and any attached capacitor/TVS branch
- [ ] `LMR16030` (9–60 V → 5 V 3 A) + `AP2112K-3.3` (3.3 V): caps, inductors, and feedback per datasheet; **≥ 2× voltage derating** on all 12/24 V caps (≥ 50 V / 63 V X7R); `EN` states defined (no floating `EN`)
- [ ] `A7670C-LASS` dedicated 3.8 V 3 A buck (`LTE_PWR_EN` GPIO11 with 100k pull-down) + **`1000 µF + 100 µF` low-ESR bulk** right at `VBAT` (≥ 10 V rated)
- [ ] `VBUS_SENSE` (`100k / 10k` 1% + 100 nF after `D1`): 24 V → ≈ 2.2 V; verify clamping so TVS peak cannot exceed 3.3 V at `GPIO1`
- [ ] Parked-drain quiescent current budget adds up to **≤ 10 mA @ 12 V** (`LMR16030`, `U4` disabled, `AP2112K`, `R300_EN` off, `LIS3DH`, `PC817` off)

## ESP32-S3-MINI-1-N8 Pins **(auto: `netlist_summary.py --pins` or supplier pin table)**
- [ ] Module is exact **`ESP32-S3-MINI-1-N8`** (8 MB flash, no PSRAM) — not `-N8U` or WROOM
- [ ] **No net on `GPIO26–32`** (internal SPI flash) and none on `GPIO33–37` (octal PSRAM / N8 unused)
- [ ] Strapping pins **`GPIO0, 3, 45, 46`** free of external inputs (`GPIO0` BOOT switch only)
- [ ] Analog nets (`VBUS_SENSE`) strictly on `ADC1` (`GPIO1–10`)
- [ ] Wake inputs (`IGN_ON` GPIO2, `ACC_INT` GPIO7) on RTC `GPIO0–21`; confirm **`TAMPER` on `GPIO39` (non-RTC)** decision — OK if polled while awake, else move to RTC pin before layout
- [ ] Native USB (`GPIO19/20`) routed to USB-C via `USBLC6` ESD (5.1k `CC` pull-downs; no extra UART bridge needed)
- [ ] Every firmware-visible net name matches `hardware/rev-r/SPEC.md §5` and `board_pins.h` conventions

## UHF RF & 4G Interfaces
- [ ] `R300` datasheet attached & verified: 865–867 MHz India band, UART logic level (3.3 V vs 5 V divider on `R300_TX` → `GPIO18`), `R300_EN` pin vs high-side load switch polarity, actual TX power (assumed 26 dBm), ≈ 0.8 A current at 5 V
- [ ] `SP4T` RF switch datasheet verified: **≥ +33 dBm** at 866 MHz, `V1/V2` accepts 3.3 V logic, truth table & switching time documented; firmware contract guarantees switching **only between inventory rounds** (never under RF)
- [ ] `A7670C-LASS`: **all four** 1.8 V signals (`TXD`, `RXD`, `DTR`, `STATUS`) level-shifted via `SN74LVC1T45` (B-side powered by modem `VDD_EXT` 1.8 V); `LTE_PWRKEY` driver polarity & pulse width documented; nano-SIM holder ESD/decoupling per SIMCom hardware guide

## Field Interfaces & Connectors
- [ ] `ACC` ignition input: `4.7k` series R + reverse `1N4148` across `PC817` opto + `10k` pull-up (`IGN_ON` LOW = on); no raw vehicle line directly to any GPIO
- [ ] Door pod (`J2`, 4 m cable): LED driver suitable for 4 m cable drop (`DOOR_LED`), `SCAN_BTN` debounce (`10k` + `100 nF`) + series R/ESD
- [ ] Locking connectors only (`J1` vehicle `+BATT/GND/ACC`, `J2` door pod 4-pin), rated ≥ 2× load current; 4 × SMA UHF + LTE RF connector labelled
- [ ] All candidate MPNs in stock or approved alternates listed; lead times > 4 weeks (`R300`, `A7670C`, `SP4T`) flagged with second source
