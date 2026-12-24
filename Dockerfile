# Compiles on the build machine's own architecture, which is much faster than emulating the target's.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /gluelb .

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS runtime
# The base image can lag behind Alpine's security fixes.
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates dnssec-root iproute2 nftables unbound
COPY deploy/edge/unbound.conf /etc/unbound/gluelb.conf

FROM runtime
COPY --from=build /gluelb /usr/local/bin/gluelb
ENTRYPOINT ["gluelb"]
