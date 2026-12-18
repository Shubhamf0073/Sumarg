# syntax=docker/dockerfile:1.7
# Staging portal image: the Vite build served by unprivileged Nginx (uid 101, :8080). Config is mounted by
# infra/staging/docker-compose.staging.yml. Build context: frontend/.
FROM node:22.12-bookworm-slim AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY . .
RUN npm run build

FROM nginxinc/nginx-unprivileged:1.27-alpine
COPY --from=build /src/dist /srv/schoolfleet/web/current
LABEL com.previa.project=schoolfleet-staging
EXPOSE 8080
