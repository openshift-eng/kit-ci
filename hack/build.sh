#!/bin/sh
set -ex

export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
GO_PKG="github.com/openshift-eng/kit-ci"
MODE="${MODE:-release}"

GIT_COMMIT="${SOURCE_GIT_COMMIT:-$(git rev-parse --verify 'HEAD^{commit}')}"
GIT_TAG="${BUILD_VERSION:-$(git describe --always --abbrev=40 --dirty)}"
BUILD_DATE="$(date -u +'%Y-%m-%dT%H:%M:%SZ')"
GOFLAGS="${GOFLAGS:--mod=vendor}"
GCFLAGS=""
LDFLAGS="${LDFLAGS} -X ${GO_PKG}/pkg/version.Raw=${GIT_TAG} -X ${GO_PKG}/pkg/version.Commit=${GIT_COMMIT} -X ${GO_PKG}/pkg/version.BuildDate=${BUILD_DATE}"

case "${MODE}" in
release)
    LDFLAGS="${LDFLAGS} -s -w"
    export CGO_ENABLED=0
    ;;
dev)
    GCFLAGS="${GCFLAGS} all=-N -l"
    ;;
esac

TARGETS="${TARGETS:-kit-ci}"

echo "Go version: $(go version)"

for target in ${TARGETS}; do
    case "${target}" in
    kit-ci)
        GO_COMPLIANCE_POLICY="exempt_all" go build ${GOFLAGS} -gcflags "${GCFLAGS}" -ldflags "${LDFLAGS}" -o "bin/kit-ci" ./cmd/kit-ci
        ;;
    esac
done
