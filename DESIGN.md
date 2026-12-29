---
system: Sumarg Design System
version: "2.1"
themes:
  - light
  - dark
color_space: oklch-aligned-hex
primitives:
  deep_navy: "#19235B"          # Light sidebar, Sign-In brand panel, Mobile Digital Pass crest
  deep_navy_dark: "#0D111E"     # Dark sidebar, Sign-In brand panel
  porcelain_bg: "#F5F7FB"       # Light canvas background (calm cool neutral)
  pure_white: "#FFFFFF"         # Light elevated cards & tables
  slate_navy_bg: "#121726"      # Dark canvas background (never #000000)
  slate_navy_card: "#1A2033"    # Dark elevated cards & tables
  cobalt: "#2446C8"             # Primary CTA, links, on-bus state (7.9:1 on #FFFFFF)
  cobalt_dark: "#3B63F6"        # Dark primary CTA (5.1:1 with #FFFFFF)
  signal_red: "#C62828"         # Strictly surgical critical alerts & not_on_bus (5.8:1)
  signal_red_dark: "#DC2626"    # Dark critical CTA & alert badge
  forest_green: "#15803D"       # Healthy / boarded / at campus (Light)
  forest_green_dark: "#4ADE80"  # Healthy / boarded / at campus (Dark)
  warm_amber: "#B45309"         # Late / sweep pending / unit offline / sound toggle (Light)
  warm_amber_dark: "#F59E0B"    # Late / sweep pending / unit offline (Dark)
  bus_yellow: "#F5B800"         # Illustration only: route-timeline bus marker & Sign-In SVG
  brand_icon_bg: "#1657CB"      # Master app & portal icon squircle background only
  brand_icon_bus: "#FBFAF5"     # Master app & portal icon warm-white bus silhouette only
  brand_icon_beacon: "#D6FF1C"  # Master app & portal icon beacon dot ONLY (banned in UI chrome)
tokens:
  light:
    sidebar_bg: "#19235B"
    sidebar_active_bg: "#263580"
    sidebar_ink: "#FFFFFF"
    sidebar_muted: "#B4C0E8"
    bg: "#F5F7FB"
    surface: "#FFFFFF"
    surface_subtle: "#EEF2F9"
    border: "#E2E7F0"
    ink: "#0F172A"
    ink_secondary: "#475569"
    ink_muted: "#64748B"
    primary: "#2446C8"
    on_primary: "#FFFFFF"
    primary_soft_bg: "#E8EEFC"
    primary_soft_ink: "#1E3A8A"
    danger: "#C62828"
    on_danger: "#FFFFFF"
    danger_soft_bg: "#FEF2F2"
    danger_soft_ink: "#B91C1C"
    success: "#15803D"
    success_soft_bg: "#DCFCE7"
    warning: "#B45309"
    warning_soft_bg: "#FEF3C7"
  dark:
    sidebar_bg: "#0D111E"
    sidebar_active_bg: "#1C2645"
    sidebar_ink: "#F1F5FF"
    sidebar_muted: "#8B98BD"
    bg: "#121726"
    surface: "#1A2033"
    surface_subtle: "#222A42"
    border: "#28324E"
    top_sheen: "inset 0 1px 0 rgba(255, 255, 255, 0.06)"
    ink: "#F1F5F9"
    ink_secondary: "#94A3B8"
    ink_muted: "#6E7B96"
    primary: "#3B63F6"
    on_primary: "#FFFFFF"
    primary_soft_bg: "#1E2E5C"
    primary_soft_ink: "#93B4FF"
    danger: "#DC2626"
    on_danger: "#FFFFFF"
    danger_soft_bg: "#35171D"
    danger_soft_ink: "#FCA5A5"
    success: "#4ADE80"
    success_soft_bg: "#143326"
    warning: "#F59E0B"
    warning_soft_bg: "#382814"
typography:
  numeric_variant: tabular-nums
  min_body_px: 13
  min_label_px: 11
motion:
  ease_out: "cubic-bezier(0.23, 1, 0.32, 1)"
  ease_in_out: "cubic-bezier(0.77, 0, 0.175, 1)"
  micro_duration_ms: 140
  press_scale: 0.97
  min_enter_scale: 0.96
targets:
  web_min_px: 36
  ios_min_pt: 44
  android_min_dp: 48
  mobile_primary_cta_dp: 50
---

# Sumarg Design System (`Light` & `Dark` — Cobalt Daylight & Calm Signal, ADR `A44`)

Canonical visual, brand, and interaction source of truth across Web (`frontend/`), Expo Mobile (`mobile/`), Pure Kotlin Jetpack Compose (`android/`), and Pure Swift 6 SwiftUI (`ios/`), anchored on `Sumarg portal theme.pdf`, the master Cobalt bus mark (`docs/brand/`), [`pbakaus/impeccable`](https://github.com/pbakaus/impeccable), [`emilkowalski/skills`](https://github.com/emilkowalski/skills), and [`ehmo/platform-design-skills`](https://github.com/ehmo/platform-design-skills) (`docs/02` ADR `A44`, superseding `A42`'s full-blue canvas).

## 1. Plain Theme Naming (`Light` & `Dark` Only)
- User-facing and DOM/code theme labels use **`Light`** and **`Dark`** only (plus **`System`** on mobile devices). Never expose legacy codenames (`Hallway`, `Midnight`) in UI toggles, tooltips, settings, or translations (`en`, `gu`, `hi`).

## 2. Calm Institutional Hierarchy & Zero Alarm Blindness
- **Deep Navy Navigation Anchor (`#19235B` Light / `#0D111E` Dark)**: Persistent Web left sidebar, 50/50 Sign-In hero panel, and Mobile Digital Campus Bus Pass crest.
- **Porcelain & Slate-Navy Work Surfaces**:
  - **Light**: Pure White (`#FFFFFF`) elevated cards over calm cool-porcelain (`#F5F7FB`) with crisp `1px` `#E2E7F0` hairlines — built for 4–6 hour glare-prone Indian campus desk monitors without eye strain.
  - **Dark**: Deep slate-navy (`#121726` canvas, `#1A2033` cards, `#28324E` hairlines + `inset 0 1px 0 rgba(255,255,255,0.06)` top inner sheen) — never pure `#000000`.
- **Cobalt Blue Primary (`#2446C8` Light / `#3B63F6` Dark)**: Primary CTAs (`Sign in`, `Save`), links, selected filter chips, active mobile tabs, and `on bus` rider pills.
- **Surgical Signal Red (`#C62828` Light / `#DC2626` Dark)**: Reserved strictly for critical safety alerts (`not_on_bus`, `left_on_bus`), critical alert row tint (`#FEF2F2` / `#35171D`), the critical `Inspect trip` / `Details` CTA, and the open-alerts sidebar badge. Never paint standard buttons red.
- **Semantic Status Colors**: Forest Green (`#15803D` / `#4ADE80`) for `At school` / `At campus` & live indicator; Warm Amber (`#B45309` / `#F59E0B`) for `Sweep pending`, `Unit offline`, late runs, and `Turn alert sound on`; School-Bus Yellow (`#F5B800`) strictly for route-timeline bus markers and the Sign-In SVG illustration.

## 3. Master App & Portal Logo (`docs/brand/`, ADR `A39` + `A44`)
- **Tier 1 Master Mark**: Cobalt Blue (`#1657CB`) rounded square + warm-white (`#FBFAF5`) minimalist front-facing bus silhouette + chartreuse/lime (`#D6FF1C`) top-right cab beacon dot (`docs/brand/app-icon-1024.png` & `docs/brand/logomark.svg`). On Deep Navy sidebars/login panels, wrap with a `1px solid rgba(255, 255, 255, 0.16)` hairline.
- **Tier 2 Monochrome Stencil**: `< 2 KB` 1-color vector (`docs/brand/logomark-mono.svg`) for Android `24dp` notification icons and 1-color UHF PVC card/enclosure print.
- **Lime Dot Containment**: `#D6FF1C` / `#D4FF24` is permitted **only inside static logo assets** — strictly banned in UI code (`.css`, `.tsx`, `.jsx`, `.kt`, `.swift`) by `deslop_scan.py`.

## 4. Operational Portal Patterns (`Sumarg portal theme.pdf`, ADR `A40` + `A41` + `A44`)
- **Dashboard (`Morning run` / active shift)**:
  - **`Needs action`**: Top 3 open alerts (critical rose-tinted row with bold red `Inspect trip` + secondary `Acknowledge`).
  - **`Every student, every bus`**: Inline stop-progress route timelines (honest Rev R state before `M8R.2`, auto-activating stop/ETA pills once AIS-140 populates `trip_stops`/`vehicle_live`) + per-student proportional pill-bar accountability strips (`at school`/`at campus`, `on bus`, `yet to board`, `absent`, `not on bus`).
  - **Bottom Split**: Feature-gated OpenStreetMap live fleet map (`Open live map`) + `Later today` scheduled return runs + `Due in 30 days` compliance links (`View bus`, `View crew`).
- **Alerts**: `Open / Acknowledged / Resolved` segmented filter, `Turn alert sound on` amber toggle, and client-side IST partitioning into **`This morning`** (individual rows) vs **`Still open from earlier days`** (rolled-up counts with expandable `Review N alerts`).
- **Sign In**: 50/50 split screen (Deep Navy left with logo, *"Every student accounted for, on every trip."*, minimal route+bus SVG; porcelain right with `A40` institution-inclusive copy `"Campus / Institution code"`, `+91` mobile, `Show` password toggle, Cobalt `Sign in`).
- **Rev R & A40 Honesty**: Never write `"No tap"` (use `"Not detected at stop"` / `"Not read on bus"`), and adapt `"school"`/`"campus"` post-login via `tenants.institution_kind`.

## 5. Micro-Interactions, Ergonomics & Anti-Slop Bans
- **Motion (`emilkowalski/skills`)**: `scale(0.97)` active press, `--ease-out: cubic-bezier(0.23, 1, 0.32, 1)` (`140ms`), explicit transition properties only (no `transition: all`), no `scale(0)` entrances, `tabular-nums` / `.monospacedDigit()` on every number/clock/ETA.
- **Platform Ergonomics (`ehmo/platform-design-skills`)**: Web `≥ 36px` controls & `2.5px` `:focus-visible`; iOS `≥ 44pt` targets & native Tab Bar; Android `≥ 48dp` targets & custom M3 `ColorScheme`.
- **Deterministic Bans (`deslop_scan.py`)**: No purple/indigo/neon gradients, no Acid Lime (`#D4FF24`/`#D6FF1C`) in UI code, no pure `#000000` dark backgrounds, no `transition: all` or `scale(0)`, no `3px+` colored left-border card side-tabs, no AI sparkle/rocket emoji chrome (`✨`, `🚀`, `🪄`, `🤖`) or marketing buzzwords.
