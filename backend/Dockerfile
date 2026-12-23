# SPDX-License-Identifier: AGPL-3.0-only
# Backend image. NOTE(Phase 0): no go.sum is committed yet (hand-written
# scaffold before a local Go toolchain existed), so the build runs
# `go mod tidy` after copying the sources. Once go.sum is committed,
# replace that with `go mod download` (ideally with a cache mount) and
# copy go.mod/go.sum in their own layer first.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY . .
RUN go mod tidy \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pagr ./cmd/pagr

FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
    && addgroup -S pagr && adduser -S pagr -G pagr
COPY --from=build /out/pagr /usr/local/bin/pagr
USER pagr
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pagr"]
CMD ["serve"]
