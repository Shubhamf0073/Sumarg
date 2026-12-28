# Rev R Layout Review Checklist

Run before the Rev R layout gate (`M8R.7`). Applies to KiCad exports (`hardware/scripts/export.sh`) and non-KiCad
supplier handoff packs (`docs/09 V35`).

- [ ] DRC clean with `--schematic-parity` (KiCad) or supplier DRC report shows zero unrouted nets / parity errors **(auto)**
- [ ] **Board outline & finish:** **100 × 70 mm, 2-layer, ENIG**; mounting holes, SMA spacing, USB-C, and locking connectors match enclosure drawing; 3D STEP checked with lid closed (including `R300`, `A7670C-LASS`, `1000 µF` cap height, and `SIM1` access)
- [ ] **50 Ω UHF RF routing (`R300` → `SP4T` → 4 × SMA):** **50 Ω coplanar waveguide with ground (CPWG)** traces **≤ 25 mm** each; stackup PDF specifies dielectric thickness, copper weight, trace width, and gap; dense ground-stitching vias along both sides of RF lines; zero stubs, zero sharp 90° bends, no switching/digital traces crossing underneath
- [ ] **RF isolation:** UHF RF section and `LTE` antenna connector separated from `LMR16030` / `U4` inductors and switch nodes; no copper pour violations under `ESP32-S3-MINI-1-N8` PCB antenna keep-out zone on **all layers**
- [ ] **Power front-end & opto creepage:** Physical order `J1` → `F1 (PTC)` → `D1 (SS56)` → `D2 (SMBJ40CA)` → bucks; **`≥ 2 mm` creepage** across `PC817` optocoupler barrier; keep `ACC` input away from 3.3 V logic pours
- [ ] **Buck hot loops & modem burst path:** Minimal switch-node hot loops on both `LMR16030` (5 V 3 A) and `U4` (3.8 V 3 A); input caps right at IC VIN/GND pins; feedback traces routed away from inductors; **`1000 µF + 100 µF` bulk caps placed directly at `A7670C-LASS` `VBAT` pins** with wide copper pours
- [ ] **High-current trace sizing:** `+BATT`, `5 V`, `3.8 V VBAT` (≥ 2 A peak / 3 A rated) sized ≥ 1.0–1.5 mm at 1 oz (or polygon pours); thermal reliefs on hand-soldered connector pads only; ground return via stitching near both bucks and `SW1`
- [ ] **Solid ground plane:** Continuous unbroken ground under `ESP32-S3-MINI-1-N8`, `R300` RF path, `SP4T`, `A7670C-LASS`, and native USB differential pair (`GPIO19/20` 90 Ω diff routed short via `USBLC6` close to USB-C)
- [ ] **Connector clearances:** Tooling/wrench clearance around all 4 SMA connectors (`D`, `C1`, `C2`, `C3`) and LTE antenna; strain-relief clearances for `J1` (`+BATT/GND/ACC`) and `J2` (4 m door pod cable); nano-SIM card insertion/removal clearance inside lid
- [ ] **Test points & silkscreen:** All bring-up test points (`3V3`, `5V`, `3V8`, `GND`, `IGN_ON`, `VBUS_SENSE`, `R300` UART, `LTE` UART, `RFSW_V1/V2`, `EN/IO0`) reachable with board seated in base; silkscreen shows board name (`Sumarg Rev R`), rev (`revA`), `J1`/`J2` pinouts, antenna port labels (`D`, `C1`, `C2`, `C3`, `LTE`), polarity marks, and date-code box; zero silkscreen on pads
- [ ] **DFM:** Fiducials and tooling holes per assembler requirements; panelisation agreed; conformal-coat keep-out areas marked on assembly drawing (exclude USB-C, SIM holder, SMA jacks, `TAMPER` microswitch, `BOOT/RESET`, buzzer hole, test points)
