# hardware/ — Sumarg Boarding Unit PCBs (Rev R)

Decisions and history: `docs/12-hardware.md`. **Rev R** (`hardware/rev-r/`) is the active production boarding unit
(`docs/12 §0`, `docs/02 A33–A35`): tapless UHF (`ESP32-S3-MINI-1-N8`, `R300`, `SP4T`, 4 antennas, `A7670C-LASS`,
`LIS3DH`, ignition, door pod — **no GNSS, no camera, no SD card, no SOS buttons, no 13.56 MHz reader, no backup cell**).

```
hardware/
  rev-r/          Active production board (Build B, ₹5,160 excl GST) — SPEC.md, bom.csv, reviews/
  rev-r-rig/      Rev R bench rig (modules wired to R1 GPIOs)         — README.md (wiring), parts.csv (order list)
  sb-c1/          HISTORICAL / SUPERSEDED (SB-C1 Waveshare carrier)   — kept for bench history only
  sb-r1/          HISTORICAL / SUPERSEDED (SB-R1 integrated outline)  — kept for bench history only
  lib/            project symbol/footprint/3D libraries (if KiCad is used)
  checklists/     Rev R schematic review, layout review, fab release
  scripts/        export.sh (kicad-cli), netlist_summary.py (+ unit tests)
  compliance.md   WPC / MTCTE / M2M / AIS-140 notes
```

## Tools & Supplier Handoff (`docs/09 V27, V35`)
- **Previa's PCB supplier designs Rev R** from the Rev R sheets (`docs/09 V27`).
- **Path A — KiCad 10.0.x deliverables (preferred):** Run `bash hardware/scripts/export.sh hardware/rev-r/<project>`
  to generate ERC, DRC (`--schematic-parity`), BOM, netlist summary, pin table, PDF, Gerbers, drill, placement, and STEP.
  CI runs the same checks in the official KiCad container when a `.kicad_pro` exists.
- **Path B — Non-KiCad CAD deliverables (`docs/09 V35`):** Require schematic PDF, full BOM CSV (MPN + Manufacturer +
  package + supplier PN + DNP + Alt MPN), Gerbers + Excellon drill + 50 Ω CPWG stackup PDF, pick-and-place CSV,
  3D STEP, ASCII/CSV netlist + MCU pin-mapping table, and supplier ERC/DRC reports before the schematic/layout gates.
- Confirm Previa's **ownership of native design files and Gerbers** in writing before placing the fabrication PO.

## Who does what
- **A human / supplier designer owns CAD sources** (`.kicad_*`, Altium, EasyEDA, etc.).
- **Agents never read or edit `.kicad_*` files** (hook-blocked: text edits silently corrupt KiCad projects).
  Agents maintain `SPEC.md`, `bom.csv`, checklists, and scripts, and run `/hw-design-review` against sanitized
  exports or supplier deliverables (`hardware/rev-r/out/` or supplier handoff folder), writing structured reports to
  `hardware/rev-r/reviews/<YYYY-MM-DD>-<gate>.md`.
- **The human (Shubham) approves every gate** (schematic, layout, fab release), bench bring-up, and spend/PO.

## Project conventions
- Every symbol/BOM line carries **MPN**, **Manufacturer**, **Supplier/LCSC PN**, **Alt MPN**, and **Status**
  (`candidate`, `verify`, `select`, `quote`). Never invent MPNs; parts without verified MPNs fail the fab gate.
- Net names for firmware-visible signals match `board_pins.h` / `docs/12 §0` (`IGN_ON`, `VBUS_SENSE`, `R300_EN`,
  `RFSW_V1`, `RFSW_V2`, `DOOR_LED`, `SCAN_BTN`, `ACC_INT`, `LTE_PWRKEY`, `LTE_PWR_EN`, `LTE_DTR`, `LTE_STATUS`,
  `BUZZER`, `LED_STAT`, `TAMPER`) so `netlist_summary.py --pins` checks ESP32-S3 rules automatically.
- **ESP32-S3-MINI-1-N8 rules:** Never use `GPIO26–32` (internal SPI flash); avoid `GPIO33–37`; keep strapping pins
  `0, 3, 45, 46` free of external inputs; analog only on `ADC1 (1–10)`; wake inputs on RTC `0–21` (note: `TAMPER`
  on `GPIO39` is non-RTC — see `hardware/rev-r/SPEC.md §5`).
- Revisions: `revA`, `revB`… on silkscreen and title block; git tag `hw-rev-r-revA` at fab release.
- Outputs go to `hardware/rev-r/out/` (git-ignored) except released fab packages in `hardware/rev-r/release/<rev>/`
  (committed & immutable): Gerbers + drill (zip), BOM, placement, schematic PDF, assembly drawing, ERC/DRC reports.

## Gates
1. **Spec sign-off** — `hardware/rev-r/SPEC.md` and `bom.csv` reviewed against `docs/12 §0`; open items in `docs/09`.
2. **Schematic gate (`M8R.7`)** — ERC clean (or waivers commented), `checklists/schematic-review.md` complete,
   `/hw-design-review` report in `hardware/rev-r/reviews/`.
3. **Layout gate (`M8R.7`)** — DRC clean (`--schematic-parity` if KiCad), `checklists/layout-review.md` complete,
   50 Ω CPWG RF ≤ 25 mm and 3D enclosure fit checked.
4. **Fab release** — `checklists/fab-release.md`; 2–3 supplier quotes for 32 units (`V27`), pilot first-article batch
   ordered first; human approves PO.
5. **Bring-up (`M8R.21`)** — bench rig (`hardware/rev-r-rig/`) and first Rev R PCBs verified via `/hw-bringup`;
   only **measured** pins enter `firmware/include/board_pins.h`.

## Fabrication
Collect **2–3 supplier quotes** (`docs/08 M8R.7`) covering bare PCB, SMT assembly, `R300`, `A7670C-LASS`, `SP4T`,
4 × antennas/leads, and harnesses. Record supplier, price (excl/incl GST), and lead time in `release/<rev>/ORDER.md`.
