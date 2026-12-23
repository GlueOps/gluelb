# Compiles on the build machine's own architecture, which is much faster than emulating the target's.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /gluelb .

FROM alpine:3.25 AS runtime
RUN apk add --no-cache ca-certificates iproute2 nftables

FROM runtime
COPY --from=build /gluelb /usr/local/bin/gluelb
ENTRYPOINT ["gluelb"]
