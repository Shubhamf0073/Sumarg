---
name: hw-design-review
description: "Review Rev R hardware specs, BOMs, kicad-cli exports, or PCB supplier deliverables (docs/12 §0, docs/09 V35) against SPEC.md, checklists, and board_pins.h."
---
# Rev R Hardware & PCB Supplier Design Review (`/hw-design-review`)

KiCad source files (`.kicad_*`) are hook-blocked; inspect sanitized exports and supplier handoff packages (`sr-firmware-hw` on `Neon`, escalated to `exec-cto` on `Carbon` for BOM/architecture trade-offs).

1. **Locate Target & Exports**: Primary product target is `hardware/rev-r/` (`docs/12 §0`; `sb-c1`/`sb-r1` are historical only). If KiCad files were delivered (`docs/09 V35`), run `bash hardware/scripts/export.sh hardware/rev-r/<project>` (or ask Shubham if `kicad-cli` is local-only) and read `out/erc-errors.json`, `out/netlist-summary.txt`, `out/pins.txt`, `out/bom.csv`, and `out/drc-errors.json`.
2. **Audit Against Rev R Requirements (`docs/12 §0`, `hardware/checklists/`)**:
   - Confirm retired blocks (GNSS, camera, SD card, 13.56 MHz reader, SOS buttons) are absent and all Rev R blocks (`ESP32-S3-MINI-1-N8`, `R300` UHF + `SP4T` 4-SMA ports, `A7670C` 1.8 V UART + SIM, `LIS3DH`, automotive 12/24 V front-end, ignition + door pod locking connectors, tamper, buzzer) are complete.
   - Verify RF 50-ohm trace/connector notes, `SP4T` non-transmitting switch safety, modem peak-current bulk capacitance, ≥2× input voltage ratings + TVS/opto protection on bus lines, ESP32-S3 pin rules, and candidate vs verified MPN status.
3. **Write Structured Review**: Save `hardware/rev-r/reviews/<YYYY-MM-DD>-<gate>.md` (`Blockers`, `Majors`, `Minors/Supplier Questions`, `Checklist Table`, `Candidate Pin Table`) and report verdict in ≤10 lines without auto-ticking human gates in `docs/08-plan.md`. End with `### Next Step`.
