#!/bin/sh
# SPDX-License-Identifier: MIT
#
# go test -exec runs a test binary through this: in a container that gets a part of one
# processor (SLOW_CPUS, 0.25 by default). It stands still for most of each 100 ms then, as on
# a machine that has much other work. make test-slow uses it.
set -eu
bin=$1
shift
exec docker run --rm --init --cpus "${SLOW_CPUS:-0.25}" --user 1000:1000 -e HOME=/tmp \
	-v "$SLOW_ROOT:$SLOW_ROOT:ro" -v "$SLOW_MODCACHE:/go/pkg/mod:ro" -v "$bin:/slow.test:ro" -w "$PWD" \
	mirror.gcr.io/library/golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 \
	/slow.test "$@"
