#!/bin/bash
# Runs Go in Docker, e.g. ./go.sh test ./... Libraries are kept in a volume, or in the directory GO_CACHE.
cd "$(dirname "$0")" && exec docker run --rm -u "$(id -u):$(id -g)" -v "$PWD":/w -w /w -v "${GO_CACHE:-gluelb-go}":/go -e HOME=/tmp -e GOCACHE=/go/cache -e GOFLAGS=-buildvcs=false ${GO_IMAGE:-golang:1.26-alpine} go "$@"
