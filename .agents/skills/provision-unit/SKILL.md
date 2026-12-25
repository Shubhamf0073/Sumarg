---
name: provision-unit
description: "Provision and register Rev R SB boarding units—MAC-to-UID derivation, Argon2id secret, Secure Boot v2 + flash encryption station checklist, UHF EPC self-test, and /admin -> Units enrollment."
---
# Rev R Unit Provisioning Checklist (`/provision-unit`)

Human-operated provisioning station (`ops-support` / `sr-firmware-hw` prepares checklist; agents never execute `espefuse` or handle plaintext unit secrets).

1. **Provisioning Station Prep (Human)**: Offline Secure Boot v2 signing token, `sdkconfig.production` Rev R image (8 MB flash layout + journal), 12 V/24 V bench supply, 4 terminated UHF ports/antennas, test UHF EPC card (`24`/`32` hex), and QR label printer.
2. **Per-Unit Station Flow (Human Runs)**: Read ESP32-S3 MAC → derive `SB-XXXXXX` → generate 32-char device secret (`devicesecret.Generate`) → burn Secure Boot v2 + release flash encryption eFuses → write `uid`, secret, MQTT broker host, and CA into encrypted NVS → verify `R300` UHF read across all 4 antenna ports + `A7670C` attach + `LIS3DH`/door pod selftest → print QR label.
3. **Superadmin Registration (`/admin → Units`)**: Enter `uid`, IMEI, ICCID, Rev R `hw_rev`, `fw_version`, and `channel` (`dev`/`beta`/`stable`). The secret is entered once and stored solely as an Argon2id hash; initial status is `stock`. Confirm reader/antenna/modem health appears on `/admin → Units` (`M8R.12`) upon first connect.
4. **Zero Secret Persistence**: Never paste or store device secrets in Git, logs, tickets, or chat; lost secret = full re-provision. End with `### Next Step`.
