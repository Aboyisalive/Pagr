# SPDX-License-Identifier: AGPL-3.0-only
# Backend image. go.mod/go.sum are committed (Phase 1), so dependencies are
# downloaded in their own layer before the sources are copied.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pagr ./cmd/pagr

FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
    && addgroup -S pagr && adduser -S pagr -G pagr
COPY --from=build /out/pagr /usr/local/bin/pagr
USER pagr
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pagr"]
CMD ["serve"]
