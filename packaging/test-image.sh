#!/bin/sh
# What the image promises: no root, a file system that nobody writes, nobody let in by
# itself, a readiness check, and an end in order.
# Usage: test-image.sh <image> <adsctl>, which is one for this machine.
set -eu
image=$1 adsctl=$2
name=adsctl-image-$$
run() { docker run --read-only --cap-drop ALL --security-opt no-new-privileges "$@"; }
fail() {
	echo "test-image: $*" >&2
	docker logs "$name" >&2 2>/dev/null || true
	exit 1
}
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT

run --rm "$image" version
[ "$(docker image inspect -f '{{.Config.User}}' "$image")" = 65532:65532 ] || fail "it runs as root"

set -- serve --listen 0.0.0.0:48898 --project /example/Tank.tmc --scenario /example/scenario.json
if run --rm "$image" "$@" 2>/dev/null; then fail "it let everybody in"; fi

run -d --name "$name" -p 127.0.0.1::48898 "$image" "$@" --insecure-allow-any-client >/dev/null
docker exec "$name" /adsctl serve --check --timeout 30s || fail "it is not ready"
address=$(docker port "$name" 48898/tcp)
"$adsctl" read Main.stSettings.sName -H "$address" -t 127.0.0.1.1.1 | grep -q 'Demo tank' || fail "no value of the scenario"

docker stop -t 20 "$name" >/dev/null
code=$(docker inspect -f '{{.State.ExitCode}}' "$name")
[ "$code" = 0 ] || fail "it ended with $code after SIGTERM"
echo "test-image: ok"
