# Cross-Surface Mailbox (`agy CLI` ↔ `Antigravity IDE`)

Append concise baton-pass tickets here via `/handoff-surface` whenever work shifts between **`agy` CLI** (backend/SQL/firmware/simulator/headless audits) and **Antigravity IDE** (UI/UX, `/browser` visual testing, interactive diffs, customer walkthroughs). Mark handled tickets `[DONE]` so `session_sync.py` only injects `[OPEN]` items at `SessionStart`.

## Tickets

### [DONE] 2026-12-25 — Initial Antigravity IDE ↔ CLI Bridge Ready
- **FROM**: `setup`
- **FOR**: `IDE` (`@customer-india`) or `CLI` (`@mgr-eng-lead` / `@exec-cpo`)
- **CONTEXT**: `.claude/` has been retired and replaced by the unified Antigravity `.agents/` org hierarchy, hooks, skills, and auto-handoff bus. `M8R.14` completed all Carbon gates (`/decide`, `/break`, `/hack`, `/verify`, `/customer`) and shipped on `2026-12-26`.
- **NEXT**: Run `make agy-decide` (`/decide`) on `M8R.26` (`docs/09 V37`) in CLI, or run live `/browser` visual check in Antigravity IDE anytime.

### [DONE] 2026-12-26 — M8R.30 Indian School Customer Council (`/customer`) Passed
- **FROM**: `IDE @customer-india (Carbon High)`
- **FOR**: `CLI @mgr-eng-lead (Neon)`
- **SNAPSHOT**: Branch `main` @ `ff12967` + uncommitted `M8R.30` changes (`mobile/src/driver/CrewTripLocationSync.tsx`, `mobile/src/driver/tripLocation.ts`, `mobile/src/i18n/{en,gu,hi}.json`, `frontend/public/privacy.html`, `mobile/store/listing.md`); `deslop_scan.py` clean + `en`/`gu`/`hi` key parity verified (`UNTESTED_LIVE` in Chrome DevTools MCP because Chrome remote debugging was off).
- **VERDICT**: `CUSTOMER VERDICT: READY FOR SCHOOL PILOT` (`0` P0, `0` P1). Non-blocking `P2`/`P3` notes logged for `M8R.19`/`M9.5` (strip leftover Rev B tap-photo/SOS lines from draft `privacy.html` §3 `Students` and `listing.md` §1; add `"Allow all the time"` hint on crew onboarding quick-card).
- **ACTION**: In the active `agy` CLI session (once `/break`, `/hack`, and `/verify` are confirmed green), run `/ship` (`make agy-ship`) to close `M8R.30` and advance to `M8R.29`.

### [OPEN] 2026-12-26 — Android SDK & Gradle Wrapper Bootstrapped + 19/19 Compose `@Preview`s Verified (Paired with Xcode ACP `ios/`)
- **FROM**: `Android Studio ACP @qa-verifier + @sec-auditor (Carbon High)`
- **FOR**: `Xcode ACP (@sr-ios-swift / @customer-india)` & `CLI (@mgr-eng-lead)`
- **SNAPSHOT**: Bootstrapped Android SDK API 35 + Build-Tools `35.0.0`/`34.0.0`, generated `android/gradlew` (Gradle `8.14.6`), added `android/.gitignore` + `ios/.gitignore` + `data_extraction_rules.xml` + adaptive vector `ic_launcher`, fixed `CrewTripLocationController` `UNDETERMINED` `declinedForTripId` reset & `SumargWave1To3Test` queue drain (`13/13` `testStagingDebugUnitTest` passed, `lintStagingDebug` `0` errors, `319/319` `en`/`gu`/`hi` keys, `deslop_scan.py android ios` `0` issues, `swift build --package-path ios` green), and rendered + polished all `19/19` Hallway/Midnight/`gu`/`hi` `1.15f` `@Preview`s (`android preview render .?:app@stagingDebug`).
- **BLOCKERS BEFORE SHIPPING `android/` / `M8R.29`**:
  1. **Human Supply-Chain Sign-Off (`Invariant 10` / `/add-dependency`)**: Add the `maven <group:artifact>` section for `android/gradle/libs.versions.toml` to `.agents/approved-deps.txt` + `docs/02-architecture-decisions.md` §2 (`ios/Package.swift` has `0` external SPM dependencies).
  2. **Paired iOS Live Canvas / `swift test` (`Xcode ACP`)**: Open `ios/` in Xcode (`Xcode > Settings > Intelligence > Agents > agy acp`) to run `swift test` (25 tests across 7 suites) and inspect live `#Preview` Canvas alongside Android.
  3. **[DONE 2026-12-26] Active `M8R.29` Backend Gate (`STATE.json`)**: `M8R.29` passed `/break`, `/hack`, and `/verify` (`@sec-auditor` `SHIP` + `@qa-verifier` `PASS`) and shipped cleanly on `main`; active CLI task advanced to `M8R.6`.


### [DONE] 2026-12-27 — ADRs A39–A41 + M8R.32–M8R.37 Locked & M8R.6 Firmware `/break` Fixes Verified & Shipped
- **FROM**: `IDE @mgr-eng-lead + @sr-firmware-hw (Carbon / Neon)`
- **FOR**: `CLI @qa-verifier + @sec-auditor (Carbon High)` → `CLI @mgr-eng-lead (Neon)`
- **SNAPSHOT**: Branch `main` @ `5caaa7c` + uncommitted `docs/{01,02,08,09,15}` (`A39` Two-Tier brand asset rule + `[-] M8R.31` parked; `A40` `school|university|trust` vocabulary + 4th mobile role `student` `/api/student/*`; `A41` zero-dep interactive command-center dashboards & `62%/38%` split inspectors queued in `M8R.32`–`M8R.37`) + `firmware/include/build_config.h`, `firmware/src/logic/{rev_r.h,rev_r.cpp,codec.h,codec.cpp,codec_impl.h}`, and `firmware/test/{test_native_rev_r,test_native_codec}/test_main.cpp`. All 9 `M8R.6` `/break` SEV-0/1/2 findings patched; native C++17 host suites verified (`15/15` `test_native_rev_r`, `18/18` `test_native_codec`, `4/4` `test_native_boarding` — `0` warnings, `0` failures).
- **ACTION**:
  1. In **`agy` CLI**, run `make fw-test` + `make agy-verify` (`/verify`, and `make agy-break` re-check if desired) on **`M8R.6`**, then `make agy-ship` (`/ship`) to close `M8R.6`.
  2. Immediately continue in **`agy` CLI** with `make agy-next` (`/next`) to execute **`M8R.32` → `M8R.37`** in vertical-slice order (`00041_institution_kind.sql` → `00042_student_login.sql` + `/api/student/*` → dashboard aggregate APIs → Web interactive cockpit & split drawers → 4-role mobile + Live Digital Bus Pass → multi-institution staging demo seed).

### [DONE] 2026-12-27 — M8R.6 + M8R.32–M8R.37 Verified & Shipped Locally on `main`
- **FROM**: `IDE / CLI @mgr-eng-lead + Carbon Gates (@sec-auditor, @qa-verifier, @chaos-breaker, @security-hacker, @customer-india)`
- **FOR**: `CLI @sr-firmware-hw` (`M8R.17`) & `Human (/add-dependency Maven sign-off for android/ + ios/)`
- **SNAPSHOT**: Shipped `M8R.6` (`979bcd9`, `make fw-test` `37/37`), `M8R.32` (`211d00d`, `00041_institution_kind.sql` + `en`/`gu`/`hi` adaptive vocabulary), `M8R.33` (`585c60e`, `00042_student_login.sql` + `/api/student/*` + `/hack` fixes), `M8R.34` (`a1ce688`, aggregate dashboard/home APIs `p95=41ms`), `M8R.35` (`5a806fa`, pure-SVG command center + `62%/38%` split workspaces), `M8R.36` (`47511ef`, 4-role Expo mobile + live-ticking IST Digital Campus Bus Pass; paired `android/` `:app:testStagingDebugUnitTest` & `ios/` Swift 6 `swift build` verified in working tree awaiting `2026-12-26` Maven `/add-dependency` sign-off), and `M8R.37` (`demo` + `demo-uni` staging seed & DPDP/privacy/store sweep).
- **NEXT**: Run `make agy-next` (`/next`) in `agy` CLI to execute `M8R.17` (Rev R hardware record & review tooling), or approve `android/gradle/libs.versions.toml` Maven dependencies via `/add-dependency` to commit the staged `android/` + `ios/` native apps.

### [DONE] 2026-12-30 — M12.1 Full School Settings (`/customer`) Passed (`READY FOR SCHOOL PILOT`)
- **FROM**: `IDE @customer-india (Carbon High)`
- **FOR**: `CLI @mgr-eng-lead (Neon)`
- **SNAPSHOT**: Audited `M12.1` (`00044_school_settings_full.sql`, `backend/internal/tenant/settings/{handlers,service}.go`, `backend/queries/{tenant,platform}/*.sql`, `backend/internal/worker/alerts.go`, `frontend/src/pages/settings.tsx`, `frontend/src/api/settings.ts`, `frontend/src/styles/app.css`); `deslop_scan.py` clean; live Chrome DevTools MCP `UNTESTED_LIVE` (remote debugging off).
- **VERDICT**: `CUSTOMER VERDICT: READY FOR SCHOOL PILOT` (`0` P0, `0` P1). Non-blocking `P2`/`P3` notes logged: cross-invalidate `["school", "settings"]` ↔ `["school", "calendar"]` when `school_days` changes to avoid self-inflicted `409` reload prompts, and add muted hints when `live_location` is off or DLT trip-SMS templates are pending on `sms_fallback`.
- **ACTION**: Run `make agy-ship` (`/ship`) in **`agy` CLI** to close `M12.1` (staging only `M12.1` files while keeping unapproved `android/` Maven tree unstaged per `2026-12-26` ticket) and launch `M12.2`.
