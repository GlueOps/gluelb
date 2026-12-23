#!/bin/bash
# Runs Go in Docker, e.g. ./go.sh test ./... Libraries are kept in a volume, or in the directory GO_CACHE.
image=golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa
# The race detector needs a C compiler.
[[ " $* " == *" -race "* ]] && image=golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50
cd "$(dirname "$0")" && exec docker run --rm -u "$(id -u):$(id -g)" -v "$PWD":/w -w /w -v "${GO_CACHE:-gluelb-go}":/go -e HOME=/tmp -e GOCACHE=/go/cache -e GOFLAGS=-buildvcs=false $image go "$@"
