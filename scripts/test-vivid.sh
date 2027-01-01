#!/bin/sh
# Run the vivid integration tests in a Linux container with the CEC and
# video nodes passed through. Works with podman (default) or docker, e.g.
# from macOS against the podman machine VM, or on a Linux host after
# scripts/vivid-setup.sh.
#
#   CEC_TEST_TV=/dev/cec0 CEC_TEST_PLAYBACK=/dev/cec1 \
#   CEC_TEST_VIDEO=/dev/video0 CEC_TEST_CONNECT=2 scripts/test-vivid.sh [go test flags]
#
# Extra arguments go to "go test" (default: -count=1 -v -run Vivid).
# Environment:
#   CEC_TEST_TV, CEC_TEST_PLAYBACK   required
#   CEC_TEST_VIDEO, CEC_TEST_CONNECT optional, enable the hotplug test
#   CONTAINER   container tool (default podman)
#   GO_IMAGE    Go image (default golang:1.26)
#   PLATFORM    image platform (default linux/<host arch>)
#   VOLUME_PREFIX  prefix of the Go cache volumes (default cec-vivid)
set -eu

: "${CEC_TEST_TV:?set CEC_TEST_TV, e.g. /dev/cec0}"
: "${CEC_TEST_PLAYBACK:?set CEC_TEST_PLAYBACK, e.g. /dev/cec1}"
CONTAINER=${CONTAINER:-podman}
GO_IMAGE=${GO_IMAGE:-golang:1.26}
VOLUME_PREFIX=${VOLUME_PREFIX:-cec-vivid}
if [ -z "${PLATFORM:-}" ]; then
	case $(uname -m) in
	arm64 | aarch64) PLATFORM=linux/arm64 ;;
	*) PLATFORM=linux/amd64 ;;
	esac
fi

root=$(cd "$(dirname "$0")/.." && pwd)

set -- ${1+"$@"}
if [ $# -eq 0 ]; then
	set -- -count=1 -v -run Vivid
fi

devices="--device $CEC_TEST_TV --device $CEC_TEST_PLAYBACK"
envs="-e CEC_TEST_TV=$CEC_TEST_TV -e CEC_TEST_PLAYBACK=$CEC_TEST_PLAYBACK"
if [ -n "${CEC_TEST_VIDEO:-}" ]; then
	devices="$devices --device $CEC_TEST_VIDEO"
	envs="$envs -e CEC_TEST_VIDEO=$CEC_TEST_VIDEO -e CEC_TEST_CONNECT=${CEC_TEST_CONNECT:-}"
fi

# label=disable: SELinux would otherwise deny access to the device nodes.
# shellcheck disable=SC2086
exec "$CONTAINER" run --rm --platform "$PLATFORM" \
	$devices $envs \
	--security-opt label=disable \
	-v "$VOLUME_PREFIX-gocache:/root/.cache" \
	-v "$VOLUME_PREFIX-gomod:/go/pkg/mod" \
	-v "$root:/src" -w /src \
	"$GO_IMAGE" go test "$@" .
