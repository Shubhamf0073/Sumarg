# Rev R Fab Release Checklist

Run before approving fabrication & assembly PO for Rev R pilot boards (`M8R.7` → `M8R.8`).

- [ ] Rev R schematic and layout gates passed; `/hw-design-review` report saved in `hardware/rev-r/reviews/` and linked in PR
- [ ] **Release package archived in `hardware/rev-r/release/<rev>/` (committed & immutable):**
  - If **KiCad** (`docs/09 V35` Path A): run `bash hardware/scripts/export.sh hardware/rev-r/<project>` on the final commit and copy `gerbers.zip`, `bom.csv`, `placement.csv`, `schematic.pdf`, `erc.json`, `drc.json`, `netlist-summary.txt`, `pins.txt`, `board.step`
  - If **non-KiCad supplier CAD** (`docs/09 V35` Path B): copy supplier Gerbers + Excellon drill zip, **2-layer ENIG 50 Ω CPWG stackup PDF**, BOM CSV, pick-and-place CSV, vector schematic PDF, assembly drawing PDF, netlist/pin-mapping table, supplier ERC/DRC reports, and 3D STEP
- [ ] Previa **IP & design-file ownership** confirmed in writing by PCB supplier (`docs/09 V35`)
- [ ] Gerbers inspected in a viewer (KiCad GerbView / fab CAM viewer): all layers present, 100 × 70 mm closed outline, ENIG finish specified, drill sizes sane, zero copper under ESP32-S3 antenna keep-out
- [ ] **BOM audit:** Every line has verified MPN + Manufacturer + supplier PN + package (zero `select`/`quote` placeholders left at PO), zero retired parts (no GNSS, camera, SD, SOS, 13.56 MHz, backup cell), DNP marked, alternates approved
- [ ] Supplier datasheets archived/checked for **`R300`**, **`SP4T` (≥ +33 dBm)**, and **`A7670C-LASS`** (plus `R300` UART level & India 865–867 MHz band compliance)
- [ ] Revision on PCB silkscreen matches release folder and git tag `hw-rev-r-<rev>`
- [ ] **2–3 supplier quotes** (PCB + SMT + modules for 32-unit KSV batch and pilot first-article qty), lead times, and shipping/GST recorded in `hardware/rev-r/release/<rev>/ORDER.md`
- [ ] Pilot first-article batch sized before ordering all 32 units (e.g., 5–10 boards to build the 2 KSV pilot buses: one 12 V, one 24 V — `M8R.8`) unless Shubham decides otherwise
- [ ] **Shubham explicitly approves the PO and spend**
