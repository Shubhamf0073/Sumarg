---
system: Sumarg Design System
version: "2.0"
themes:
  - light
  - dark
color_space: oklch-aligned-hex
primitives:
  royal_blue: "#20309A"       # oklch(0.36 0.17 266) — 10.35:1 WCAG AAA on #FFFFFF
  pure_white: "#FFFFFF"       # oklch(1.00 0.00 0)
  tomato_red: "#BB232B"       # oklch(0.49 0.18 25)  — 6.24:1 WCAG AA+ on #FFFFFF
  royal_blue_dark: "#2B3FBF"  # solid CTA fill in dark mode (7.4:1 with #FFFFFF)
  royal_ink_dark: "#7B96FF"   # interactive text & route polyline in dark mode (6.5:1)
  tomato_red_dark: "#EE4B4B"  # halation-tuned luminous tomato in dark mode (5.6:1)
tokens:
  light:
    bg: "#20309A"
    surface: "#2536A8"
    sidebar_and_header: "#1B2886"
    on_sidebar_and_header: "#FFFFFF"
    surface_subtle: "#1C2A8C"
    border: "rgba(255, 255, 255, 0.22)"
    ink: "#FFFFFF"
    ink_secondary: "rgba(255, 255, 255, 0.90)"
    ink_muted: "rgba(255, 255, 255, 0.72)"
    primary: "#BB232B"
    on_primary: "#FFFFFF"
    signal: "#BB232B"
    success: "#4ADE80"
    warning: "#FBBF24"
    danger: "#FF9499"
  dark:
    bg: "#0D1447"
    surface: "#141E66"
    sidebar_and_header: "#090E36"
    surface_subtle: "#1A2780"
    border: "rgba(255, 255, 255, 0.16)"
    top_sheen: "inset 0 1px 0 rgba(255, 255, 255, 0.08)"
    ink: "#FFFFFF"
    ink_secondary: "rgba(255, 255, 255, 0.88)"
    ink_muted: "rgba(255, 255, 255, 0.68)"
    primary: "#BB232B"
    primary_ink: "#FFFFFF"
    on_primary: "#FFFFFF"
    signal: "#E02F38"
    success: "#4ADE80"
    warning: "#FBBF24"
    danger: "#FF8A8F"
    danger_fill: "#BB232B"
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

# Sumarg Design System (`Light` & `Dark` — Royal Blue · Pure White · Tomato Red)

Canonical visual and interaction source of truth across Web (`frontend/`), Expo Mobile (`mobile/`), Pure Kotlin Jetpack Compose (`android/`), and Pure Swift 6 SwiftUI (`ios/`), incorporating craft standards from [`pbakaus/impeccable`](https://github.com/pbakaus/impeccable), [`emilkowalski/skills`](https://github.com/emilkowalski/skills), and [`ehmo/platform-design-skills`](https://github.com/ehmo/platform-design-skills) (`docs/02` ADR `A42`).

## 1. Plain Theme Naming (`Light` & `Dark` Only)
- User-facing and DOM/code theme labels use **`Light`** and **`Dark`** only (plus **`System`** on mobile devices). Never expose internal codenames (`Hallway`, `Midnight`) in UI toggles, tooltips, settings, or translations (`en`, `gu`, `hi`).

## 2. The `90 / 8 / 2` Institutional Transit Color Proportion (`impeccable` OKLCH Tinting)
- **90% Pure White & Royal-Tinted Neutrals**:
  - **Light**: Pure White (`#FFFFFF`) cards and work surfaces over a whisper-cool `266°` Royal-tinted porcelain canvas (`#F6F8FC`) separated by `1px` `#DFE4F0` hairlines.
  - **Dark**: Deep Royal-tinted night (`#070A14` canvas, `#0E1324` elevated surfaces, `#222C4D` hairlines + `inset 0 1px 0 rgba(255,255,255,0.06)` top inner highlight)—never pure `#000000`.
- **8% Royal Blue Authority (`#20309A` Light / `#2B3FBF` & `#7B96FF` Dark)**:
  - Primary CTA buttons (`10.35:1` WCAG AAA with `#FFFFFF` text in sunlight), route polylines, selected filter chips, and the Digital Campus Bus Pass crest header.
- **2% Surgical Tomato Red Signal (`#BB232B` Light / `#EE4B4B` Dark)**:
  - Our *"one unexpected colour"*: restricted to the active navigation rail/underline, the brand-crest beacon pip, the live-ticking IST Digital Pass `LIVE` seal, active journey-step/bus-pin rings, and high-priority alert triage (`DR-07` `left_on_bus`, `not_on_bus`, late start).
  - **Zero Alarm Blindness**: Healthy/boarded states remain Forest Emerald (`#137A3E` Light / `#4ADE80` Dark) and cautions remain Warm Amber (`#A16207` / `#FBBF24`).

## 3. Micro-Interactions & Motion (`emilkowalski/skills`)
- **Tactile Press Feedback**: Interactive buttons scale to `0.97` on active press (`transform: scale(0.97)`) and release smoothly without bounce.
- **Snappy Easing & Composite-Only Properties**: Animate `transform`, `opacity`, `background-color`, and `border-color` only using `--ease-out: cubic-bezier(0.23, 1, 0.32, 1)` (`120–180ms`). Never use `transition: all` and never enter popovers/modals from `scale(0)` (start from `scale(0.96)` + `opacity: 0`).
- **Zero-Jitter Numerals**: Every clock, ETA, speed, rider count, phone number, UHF EPC, and `₹` figure enforces `tabular-nums` (`tnum` / `.monospacedDigit()`).

## 4. Platform-Idiomatic Ergonomics (`ehmo/platform-design-skills`)
- **Web (`frontend/`)**: Persistent `62% / 38%` URL-synced Master-Detail split workspaces on desktop (`≥1024px`), collapsible sheet on narrow viewports, `2.5px` high-contrast `:focus-visible` outlines (`outline-offset: 2px`), WCAG 2.2 AA (`≥4.5:1` text, `≥3:1` UI boundaries).
- **iOS (`ios/`, `mobile/`)**: `≥44 × 44pt` hit targets (`50pt` thumb-zone CTAs), 3–4 tab bottom Tab Bar (no hamburger drawers), San Francisco Dynamic Type + `.monospacedDigit()`.
- **Android (`android/`, `mobile/`)**: `≥48 × 48dp` hit targets, custom Material 3 `ColorScheme` (never stock purple M3), custom `<Text>` / font metrics preventing Gujarati & Hindi (`gu`/`hi`) vertical clipping, readable edge-to-edge system bars in `Light` and `Dark`.

## 5. Deterministic Anti-Slop Bans (`deslop_scan.py`)
1. No purple/indigo/neon-cyan gradients or Acid Lime (`#D4FF24`).
2. No pure `#000000` dark backgrounds.
3. No `transition: all` or `transform: scale(0)` entrances.
4. No thick colored `border-left: 3px/4px solid` card side-tabs (`impeccable` side-tab ban) or nested cards-in-cards.
5. No AI sparkle/rocket emoji chrome (`✨`, `🚀`, `🪄`, `🤖`) or filler buzzwords (*"Seamless"*, *"Empower"*, *"Next-gen"*).
