#!/bin/sh
set -ex

GO_PKG="github.com/openshift-eng/kit-ci"
GIT_TAG="${BUILD_VERSION:-$(git describe --always --abbrev=40 --dirty)}"
LDFLAGS="${LDFLAGS} -X ${GO_PKG}/pkg/version.Raw=${GIT_TAG}"

if [ "${IS_CONTAINER}" != "" ] || [ "${OPENSHIFT_CI}" != "" ]; then
    go test -ldflags "${LDFLAGS}" ./... "${@}"
else
    # LDFLAGS is deliberately not passed in: the container sees the
    # same working tree and computes it again, and handing it over as
    # well would stamp the version twice.
    podman run --rm \
        --env IS_CONTAINER=TRUE \
        --volume "${PWD}:/go/src/${GO_PKG}:z" \
        --workdir "/go/src/${GO_PKG}" \
        docker.io/golang:1.26 \
        ./hack/go-test.sh "${@}"
fi
