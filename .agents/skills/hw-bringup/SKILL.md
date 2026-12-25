---
name: hw-bringup
description: "Step-by-step bench bring-up of the Rev R UHF boarding unit (hardware/rev-r-rig or Rev R PCB) with Shubham at the bench—power rails, R300 UHF + SP4T antennas, A7670C 4G, LIS3DH, door pod, and board_pins.h."
---
# Rev R Hardware Bench Bring-Up (`/hw-bringup`)

Human-in-the-loop workflow (`sr-firmware-hw` on `Neon`). Agents never flash boards, open serial monitors, or burn eFuses (hook-blocked); prepare exact commands and interpret logs Shubham pastes.

1. **Pin & Wiring Verification First**:
   - Cross-check `hardware/rev-r-rig/README.md` / `parts.csv` (or `bash hardware/scripts/export.sh` `out/pins.txt` on Rev R PCBs) against `docs/12-hardware.md §0`: no inputs on strapping GPIOs `0/3/45/46`, nothing on `33–37`, analog on `ADC1 (1–10)`, wake inputs on `0–21`, `A7670C` 1.8 V UART0 level translation, `R300` UART1 + EN, and `SP4T` antenna truth table (RF terminated before transmit!). Propose a pin table before editing `board_pins.h`.
2. **Power & Transient Checks (Human + Meter)**:
   - Rig: USB-C 5 V + dedicated 4G/UHF rail current capacity; Rev R PCB: 12 V / 24 V / 36 V bus supply, reverse polarity, cranking dip, and post-ignition hold/parked drain.
3. **Per-Block Selftest Log Diagnosis**:
   - Human flashes `-DSELFTEST` image and pastes logs for: `modem` (`A7670C` AT, SIM, CSQ, TLS/MQTT attach, network time `tq`), `uhf` (`R300` version, EPC read across each `SP4T` port 1–4 switched strictly between rounds), `imu` (`LIS3DH` WHO_AM_I & motion interrupt), `ign` (ignition sense), `door` (door pod sensor, LED, button, buzzer), `tamper`, and `flash` (8 MB partition + 7-day journal ring).
4. **Record Only Proven Pins**: Commit verified pins into `firmware/include/board_pins.h` under the Rev R `HW_REV` (leaving any unproven pin `#error`) and log bench evidence in `docs/12-hardware.md`. End with `### Next Step`.
