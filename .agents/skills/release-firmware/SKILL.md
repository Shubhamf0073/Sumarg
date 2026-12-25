---
name: release-firmware
description: "Build, version, offline-sign, and roll out a Rev R ESP32-S3 firmware release across dev -> beta -> stable channels with reader/antenna/journal health monitoring."
---
# Rev R Firmware Release & Staged OTA (`/release-firmware`)

1. **Pre-Tag Verification**: Run `make fw-test` (all native C++17 host tests green) and `pio run` for the active Rev R environment (`M8R.21+`); record release notes in `firmware/README.md`.
2. **Version & Tag**: Bump `FW_VERSION` in `firmware/platformio.ini`; **ask Shubham** before tagging and pushing `fw-vX.Y.Z`.
3. **Offline Signing (Human)**: Print the exact Secure Boot v2 + ECDSA P-256 OTA SHA-256 signing commands for the air-gapped signing machine (agents never hold signing keys).
4. **Staged Channel Rollout (`/admin → Firmware`)**:
   - `dev`: Bench rig / internal test units first; verify clean A/B boot, flash journal persistence, and `/admin → Units` reader + 4-antenna + modem health (`M8R.12`).
   - `beta`: 5% of field buses (OTA deferred automatically while a trip is running); monitor 48 h for 0 rollbacks, boot reasons, door/cabin/empty-bus scan continuity, and online heartbeat stability.
   - `stable`: Promote only after 48 h with 0 rollbacks and zero new error events; rollback = point channel target back to prior signed version. End with `### Next Step`.
