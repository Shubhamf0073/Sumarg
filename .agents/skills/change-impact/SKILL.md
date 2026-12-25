---
name: change-impact
description: "Map a proposed hardware, tracker-vendor, or school-policy change against docs/05 (DR-01..DR-08), docs/08 (M8R), docs/09, and current code before editing anything."
---
# Domain, Hardware & Policy Change-Impact Analysis (`/change-impact`)

1. **Read Only Relevant Sections**: Use `bash .agents/scripts/docsec.sh` on `docs/05-domain-rules.md "3."`, `docs/08-plan.md "M8R"`, `docs/09-open-questions.md`, `docs/12-hardware.md "0."`, and `docs/13-device-protocol.md` (delegating code lookups to `jr-repo-scout` on `Helium`).
2. **Preserve `DR-01..DR-08` State Separation**:
   - Keep parent-declared absence, automatic `not_on_bus` (`M8R.14`), explicit missing-rider reports, and empty-bus `left_on_bus` (`M8R.13`) distinct.
   - Separate UHF reader health, AIS-140 vendor tracker GPS, and driver-phone GPS (`M8R.30`), and account for buses with **no driver smartphone session**.
   - Distinguish a confirmed empty cabin scan from missing/offline scan data.
3. **Output**: Compact impact table (`Doc/Code Path`, `Current Behavior`, `Proposed Delta`, `Impacted M8R/M9 Tasks`, `Required Two-School/Sim Test`, `Decision Owner`), followed by ≤3 open decisions for `@exec-cpo` / `@exec-cto` (`Carbon`) and `### Next Step`.
