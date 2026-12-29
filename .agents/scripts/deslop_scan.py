#!/usr/bin/env python3
"""deslop_scan.py — Deterministic anti-AI-slop & human-craft UI scanner for Sumarg (Web + Kotlin + Swift).

Flags concrete "AI-coded" tells in modified or target UI files (.css, .tsx, .jsx, .kt, .swift):
  1. Generic AI purple/indigo/violet/neon-cyan gradients (CSS, Compose, or SwiftUI LinearGradient)
  2. Pure #000000 / Color.Black / Color.black backgrounds instead of Sumarg Dark slate-navy (#121726 / #1A2033)
  3. Layout-thrashing `transition: all` in CSS (animate transform/opacity/color specifically)
  4. Acid Lime (#D4FF24 / #D6FF1C / #C8F526) leaked into UI code (allowed strictly inside static logo assets)
  5. AI emoji chrome (sparkles/rockets) inside production UI components
  6. Generic AI marketing buzzwords ("Seamless", "Empowering", "Unlock your", "Supercharge", "Next-gen")
  7. Stock Android wizard palette (Purple80/Purple40) or plaintext token storage (SharedPreferences / UserDefaults)

Usage:
  python3 .agents/scripts/deslop_scan.py [file_or_dir ...]
Exits 0 if clean, 1 if findings are detected. Pure Python stdlib.
"""
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
UI_EXTS = {".css", ".tsx", ".jsx", ".kt", ".swift"}
SKIP_DIRS = {"node_modules", "dist", "build", ".build", "DerivedData", ".git", ".expo", ".pio", "api"}

RULES: list[tuple[str, set[str], re.Pattern[str], str]] = [
    (
        "ai-gradient",
        {".css", ".tsx", ".jsx", ".swift"},
        re.compile(
            r"linear-gradient\([^)]*(?:#6366f1|#8b5cf6|#a855f7|#9333ea|#ec4899|#06b6d4|purple|indigo|violet|fuchsia)"
            r"|\b(?:from|via|to)-(?:purple|indigo|violet|fuchsia)-\d{2,3}\b"
            r"|LinearGradient\([^)]*\.(?:purple|indigo|pink)\b",
            re.I,
        ),
        "Banned AI purple/indigo/neon gradient — use Sumarg Light/Dark surfaces (#F5F7FB / #121726) + Cobalt Blue (#2446C8).",
    ),
    (
        "acid-lime-ui",
        {".css", ".tsx", ".jsx", ".kt", ".swift"},
        re.compile(r"#(?:d4ff24|d6ff1c|c8f526)\b|0xFF(?:D4FF24|D6FF1C|C8F526)\b|0x(?:D4FF24|D6FF1C|C8F526)\b", re.I),
        "Acid/chartreuse lime is restricted strictly to static brand logo assets (ADR A44) — never use in UI chrome, text, or buttons.",
    ),
    (
        "transition-all",
        {".css", ".tsx", ".jsx"},
        re.compile(r"transition\s*:\s*all\b|\btransition-all\b", re.I),
        "Avoid `transition: all` (emilkowalski/skills) — transition explicit properties (`transform`, `opacity`, `background-color`, `border-color`).",
    ),
    (
        "scale-zero-entrance",
        {".css", ".tsx", ".jsx"},
        re.compile(r"transform\s*:\s*[\"']?scale\(\s*0(?:\.0+)?\s*\)", re.I),
        "Never animate UI entrances from `scale(0)` (emilkowalski/skills) — start from `scale(0.96)` with opacity.",
    ),
    (
        "card-side-tab-border",
        {".css", ".tsx", ".jsx"},
        re.compile(r"border-left\s*:\s*[3-9]px\s+solid\b|borderLeftWidth\s*:\s*[3-9]\b", re.I),
        "Avoid thick 3px+ colored left-border side-tabs on cards/alerts (pbakaus/impeccable anti-slop rule) — use 1px hairlines + semantic status dot/pill.",
    ),
    (
        "pure-black-bg",
        {".css", ".tsx", ".jsx", ".kt", ".swift"},
        re.compile(
            r"(?:background(?:-color)?\s*:\s*#000(?:000)?\b|bg\s*:\s*[\"']#000(?:000)?[\"']"
            r"|background\s*=\s*Color\.Black\b|Color\(0xFF000000\)"
            r"|\.background\(\s*(?:Color\.black|UIColor\.black)\s*\))",
            re.I,
        ),
        "Pure #000000 background looks harsh/artificial — use Sumarg Dark slate-navy (`#121726` / `#1A2033`).",
    ),
    (
        "ai-emoji-chrome",
        {".tsx", ".jsx", ".kt", ".swift"},
        re.compile(r"[✨🚀🪄🤖]"),
        "Remove AI decorative emoji chrome (`✨`, `🚀`, `🪄`, `🤖`) from product UI.",
    ),
    (
        "ai-buzzword-copy",
        {".tsx", ".jsx", ".kt", ".swift"},
        re.compile(
            r"\b(?:seamlessly|empower(?:ing)?\s+your|unlock\s+your|supercharge\s+your|revolutioniz(?:e|ing)|next-generation\s+platform|elevate\s+your)\b",
            re.I,
        ),
        "Replace generic AI marketing buzzword with plain, direct school-transport language.",
    ),
    (
        "stock-android-template",
        {".kt"},
        re.compile(r"\b(?:Purple80|Purple40|PurpleGrey80|PurpleGrey40|Pink80|Pink40)\b|0xFF6200EE|0xFF3700B3", re.I),
        "Stock Android Studio wizard palette detected — replace with Sumarg Light & Dark `SumargTheme` tokens (Cobalt #2446C8).",
    ),
    (
        "insecure-token-prefs",
        {".kt"},
        re.compile(r"getSharedPreferences\([^)]*(?:auth|token|session)", re.I),
        "Never store session tokens in plaintext SharedPreferences — use Android Keystore-backed encrypted storage.",
    ),
    (
        "insecure-token-userdefaults",
        {".swift"},
        re.compile(r"(?:UserDefaults\.standard|@AppStorage)\b[^\n]*(?:auth|token|session|bearer)", re.I),
        "Never store session/bearer tokens in UserDefaults or @AppStorage — use iOS Keychain Services.",
    ),
]


def is_test_file(path: Path) -> bool:
    name = path.name.lower()
    posix_low = path.as_posix().lower()
    return (
        ".test." in name
        or ".spec." in name
        or name.endswith(("test.kt", "tests.kt", "test.swift", "tests.swift"))
        or "androidtest" in posix_low
        or "/test/" in posix_low
        or "/tests/" in posix_low
    )


def collect_files(targets: list[str]) -> list[Path]:
    if not targets:
        defaults = [
            ROOT / "frontend/src",
            ROOT / "mobile/app",
            ROOT / "mobile/src/ui",
            ROOT / "android",
            ROOT / "ios",
        ]
        targets = [str(d) for d in defaults if d.exists()]
    files: list[Path] = []
    for raw in targets:
        p = (Path(raw) if Path(raw).is_absolute() else (ROOT / raw)).resolve()
        if not p.exists():
            continue
        if p.is_file():
            if p.suffix in UI_EXTS and not is_test_file(p):
                files.append(p)
        elif p.is_dir():
            for child in sorted(p.rglob("*")):
                if any(part in SKIP_DIRS for part in child.parts):
                    continue
                if child.is_file() and child.suffix in UI_EXTS and not is_test_file(child):
                    files.append(child)
    return files


def scan_files(paths: list[Path]) -> list[str]:
    findings: list[str] = []
    for path in paths:
        try:
            text = path.read_text(encoding="utf-8")
        except Exception:
            continue
        try:
            rel = path.relative_to(ROOT).as_posix()
        except ValueError:
            rel = path.as_posix()
        ext = path.suffix
        for lineno, line in enumerate(text.splitlines(), start=1):
            if "deslop-ignore" in line:
                continue
            for code, exts, pattern, msg in RULES:
                if ext in exts and pattern.search(line):
                    findings.append(f"{rel}:{lineno} [{code}] {msg}")
    return findings


def main() -> int:
    files = collect_files(sys.argv[1:])
    findings = scan_files(files)
    if findings:
        print(f"deslop_scan: {len(findings)} UI craft issue(s) found:")
        for item in findings[:25]:
            print("  " + item)
        if len(findings) > 25:
            print(f"  ... ({len(findings) - 25} more)")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
