# SPDX-License-Identifier: AGPL-3.0-only
# Dev image for the Vite frontend. package-lock.json is committed, so
# this uses `npm ci` for a reproducible install.
FROM node:22-alpine

WORKDIR /app
COPY package.json package-lock.json ./
# Skip onnxruntime-node's CUDA binary download from nuget.org (see
# deploy/Dockerfile.caddy).
ENV ONNXRUNTIME_NODE_INSTALL_CUDA=skip
RUN npm ci --no-audit --no-fund
COPY . .

EXPOSE 5173
CMD ["npm", "run", "dev", "--", "--host", "0.0.0.0", "--port", "5173"]
