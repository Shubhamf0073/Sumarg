---
trigger: glob
globs: "infra/**, .github/**, backend/Dockerfile, Makefile"
description: "Staging (MacBook Cloudflare Tunnel) and production (in-house edge server / shared VPS) infrastructure rules."
---
# Infrastructure & CI/CD Rules (`infra/`, `.github/`, `Makefile`)

- **Two Environments (`docs/02 A37`, `docs/06`)**:
  - **Staging (`infra/staging/`, `M11`)**: Runs locally on MacBook via Colima/Docker + Cloudflare Tunnel (`staging-sumarg.previasoftwares.com`) with `APP_ENV=staging` (refuses real SMS and real FCM pushes; demo data only).
  - **Production (`infra/`, `M9.1`)**: Targets Previa's in-house Lenovo ThinkEdge SE100 (and legacy shared VPS config)—bind services to `127.0.0.1`, respect container memory caps, and never touch other Previa apps' containers, volumes, or Nginx sites.
- **Human Approval Gates**: Never run `ssh`, `scp`, `rsync`, production `docker compose -f infra/docker-compose.yml`, or remote deploys autonomously. Edits to production `infra/` and `.github/workflows/` require explicit owner confirmation.
- **Secrets Hygiene**: `.env*` and `db.env` are hook-blocked and never read or logged. Document new config keys with comments in `infra/.env.example`, `infra/db.env.example`, and `infra/staging/*.example`.
- **Container & Script Hardening**: Distroless, non-root, read-only rootfs, `no-new-privileges`, `/app/schoolfleet healthcheck`; pin base images, PlatformIO packages, and GitHub Actions SHAs. All shell scripts use `set -euo pipefail`, stay idempotent, and pass `shellcheck`; run `nginx -t` before reloads.
