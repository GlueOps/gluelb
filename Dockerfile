FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /gluelb .
FROM alpine:3.25
RUN apk add --no-cache ca-certificates iproute2 nftables
COPY --from=build /gluelb /usr/local/bin/gluelb
ENTRYPOINT ["gluelb"]
