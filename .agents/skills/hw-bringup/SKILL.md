---
name: hw-bringup
description: "Step-by-step bench bring-up of the Rev R UHF boarding unit (hardware/rev-r-rig or Rev R PCB) with Shubham at the bench—power rails, R300 UHF + SP4T antennas, A7670C 4G, LIS3DH, door pod, and board_pins.h."
---
# Rev R Hardware Bench Bring-Up (`/hw-bringup`)

Human-in-the-loop workflow owned by **`sr-firmware-hw`** (the unified Rev R firmware & hardware bring-up agent, on `Neon`). Agents never flash boards, open serial monitors, or burn eFuses (hook-blocked); prepare exact commands and interpret logs Shubham pastes.

1. **Pin & Wiring Verification First (`hardware/rev-r/SPEC.md §5`, `docs/12 §0`)**:
   - Cross-check `hardware/rev-r-rig/README.md` / `parts.csv` (rig) or Rev R PCB `out/pins.txt` / supplier pin-mapping table (`docs/09 V35`) against `docs/12-hardware.md §0`:
     - **`ESP32-S3-MINI-1-N8`** (8 MB flash, no PSRAM): **`GPIO26–32` (internal SPI flash) unused**, `GPIO33–37` unused, no inputs on strapping `0/3/45/46`, analog on `ADC1 (1–10)`, wake inputs (`IGN_ON` GPIO2, `ACC_INT` GPIO7) on RTC `0–21`.
     - **Flag `TAMPER` on `GPIO39` (non-RTC):** cannot wake from deep sleep; verify whether polled-only or moved to an RTC pin at schematic gate `M8R.7`.
     - On `DevKitM-1` rig only: verify USB-UART bridge does not load `GPIO43/44` (use native USB port `GPIO19/20` only).
     - `A7670C-LASS` 1.8 V `SN74LVC1T45` translation on `TXD/RXD/DTR/STATUS`, `R300` UART1 level (3.3 V vs 5 V divider) & `EN` polarity, `SP4T` truth table (**all 4 RF ports loaded with antenna or 50 Ω termination before `R300_EN` goes high!**).
   - Propose a measured pin table before editing `board_pins.h`.
2. **Power & Transient Checks (Human + Meter)**:
   - Rig: current-limited PSU at 12 V / 24 V (2 A limit); confirm `5.0 V` (`R300` rail) and `3.8 V` (`A7670C` rail with `1000 µF + 100 µF` bulk) with a meter before connecting modules. Confirm nothing > 3.3 V hits an ESP32-S3 pin and only 1.8 V hits modem logic.
   - Rev R PCB: 12 V / 24 V / 36 V bus supply, reverse polarity (`SS56`), TVS/PTC behaviour, cranking dip, permanent `+BATT` hold for 2 & 10 min post-ignition empty-bus scans, and parked drain (target ≤ 10 mA @ 12 V).
3. **Per-Block Selftest Log Diagnosis**:
   - Human flashes `-DSELFTEST` image and pastes logs for: `modem` (`A7670C-LASS` AT, nano-SIM, CSQ, TLS/MQTT attach, network time `tq`), `uhf` (`R300` version, EPC read across each `SP4T` port `D/C1/C2/C3` switched **strictly between inventory rounds**), `imu` (`LIS3DH` `WHO_AM_I` `0x33` & `ACC_INT` motion wake), `ign` (`IGN_ON` LOW = on via `PC817`), `door` (`DOOR_LED`, `SCAN_BTN` over 4 m cable, `BUZZER`), `tamper`, `vbus` (`VBUS_SENSE` ADC1 accuracy), and `flash` (8 MB N8 partition + 7-day journal ring).
4. **Record Only Proven Pins**: Commit verified pins into `firmware/include/board_pins.h` under the new Rev R `HW_REV` (leaving any unproven pin `#error`), keep native rig UART workaround isolated to the rig PlatformIO env, and log bench evidence in `docs/12-hardware.md`. End with `### Next Step`.
