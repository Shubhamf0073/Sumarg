---
trigger: glob
globs: "hardware/**"
description: "Rev R hardware specification, BOM, bench rig, and KiCad export review rules."
---
# Hardware Rules (`hardware/`, Rev R)

Decisions: `docs/12-hardware.md §0`. Workflow: `hardware/README.md`. Active rig & specs: `hardware/rev-r-rig/` and `hardware/rev-r/` (`SB-C1`/`SB-R1` folders are historical reference only).

- **KiCad Sources Closed**: Never read or edit `.kicad_sch`, `.kicad_pcb`, `.kicad_pro`, `.kicad_sym`, `.kicad_mod`, `.kicad_dru`, or `*-lib-table` files (hook-blocked). Run `bash hardware/scripts/export.sh <board>/<project>` (or inspect supplier handoff exports per `docs/09 V35`) and read `out/netlist-summary.txt`, `out/pins.txt`, `out/erc*.json`, `out/drc*.json`, and `out/bom.csv`.
- **Permitted Agent Edits**: `SPEC.md`, `bom.csv`, `parts.csv`, checklists, `bringup-test.md`, `compliance.md`, Python/shell verification scripts + unit tests, and `<board>/reviews/*.md`. Frozen `<board>/release/<rev>/` packages are immutable.
- **Part & Pin Discipline**: Mark MPNs as **candidates** (or `"select"`) until datasheet, stock, voltage rating (≥2× working on 12/24 V bus inputs), and price are human-verified—never invent MPNs. Enforce ESP32-S3-MINI-1-N8 pin rules: no inputs on strapping GPIOs `0/3/45/46`; avoid `33–37`; analog on `ADC1 (1–10)`; RTC wake inputs on `0–21`; match `board_pins.h` net names.
- **Cross-Doc Sync & Spend Gate**: Power, connector, or antenna changes update `SPEC.md`, `bom.csv`, and `docs/12` together. Never order parts, PCBs, or lab time—prepare notes/quotes for Shubham.
