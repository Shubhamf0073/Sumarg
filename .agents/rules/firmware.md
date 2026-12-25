---
trigger: glob
globs: "firmware/**"
description: "ESP32-S3 PlatformIO firmware rules for the Rev R tapless UHF boarding unit."
---
# Firmware Rules (`firmware/`, ESP32-S3 Rev R)

Read only needed doc sections via `bash .agents/scripts/docsec.sh docs/14-firmware.md "<section>"`, `docs/13`, and `docs/12 §0`.

- **Rev R Target (`docs/12 §0`, `docs/02 A33/A35`)**: `ESP32-S3-MINI-1-N8` (no PSRAM) + `R300` UHF reader (`UART1`) + `SP4T` 4-antenna switch + `A7670C` 4G modem (`UART0`, 1.8 V) + `LIS3DH` accelerometer + ignition + door pod. **No GNSS, camera, SD card, SOS buttons, or display.** Switch antennas strictly between inventory rounds—never while R300 transmits RF.
- **Pin Safety**: Pins live exclusively in `include/board_pins.h` keyed by `HW_REV`. Unverified pins stay `#error` until measured on hardware (`M8R.21`)—wrong strapping/PWRKEY GPIOs damage boards. Legacy `HW_REV 0–2` stubs stay untouched for host-test history.
- **Pure C++17 Logic (`src/logic/`)**: Zero Arduino/ESP-IDF headers, zero heap allocations after construction, fits N8 RAM without PSRAM, host-tested via `make fw-test` (`pio test -e native`). Keep all testable state machines here (card state `OUT`/`AT_DOOR`/`IN` with hold-off, door watch, 20 s post-departure cabin scan, 3 campus departure scans, 2 & 10 min post-ignition empty-bus scans, R300 frame parser, codec).
- **Journal-Before-Send**: Sample → journal in internal flash with monotonic `seq` (7-day ring) → publish → advance acked pointer on `PUBACK` (with backoff when `PUBACK` is withheld). Distinguish missing scans from confirmed empty scans.
- **Protocol & Hardware Safety**: Short keys match `backend/platform/protocol/schemas/*.v1.json` (`/device-protocol`). Never run `pio run -t upload`, `esptool`, `espefuse`, or `espsecure` (hook-blocked; human runs `/hw-bringup`).
