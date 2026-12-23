# Compiles on the build machine's own architecture, which is much faster than emulating the target's.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /gluelb .

FROM alpine:3.25 AS runtime
RUN apk add --no-cache ca-certificates dnssec-root iproute2 nftables unbound
COPY deploy/edge/unbound.conf /etc/unbound/gluelb.conf

FROM runtime
COPY --from=build /gluelb /usr/local/bin/gluelb
ENTRYPOINT ["gluelb"]
