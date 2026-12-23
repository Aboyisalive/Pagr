# SPDX-License-Identifier: AGPL-3.0-only
# Dev image for the Vite frontend. NOTE(Phase 0): no package-lock.json is
# committed yet, so this runs `npm install` rather than `npm ci`. Once a
# lockfile is committed, copy it in and switch to `npm ci`.
FROM node:22-alpine

WORKDIR /app
COPY package*.json ./
RUN npm install --no-audit --no-fund
COPY . .

EXPOSE 5173
CMD ["npm", "run", "dev", "--", "--host", "0.0.0.0", "--port", "5173"]
