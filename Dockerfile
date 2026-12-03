FROM docker.io/library/golang:1.26 AS builder
WORKDIR /go/src/github.com/openshift-eng/kit-ci
COPY . .
RUN TARGETS=kit-ci hack/build.sh

FROM quay.io/centos/centos:stream9-minimal
COPY --from=builder /go/src/github.com/openshift-eng/kit-ci/bin/kit-ci /usr/bin/kit-ci
ENTRYPOINT ["/usr/bin/kit-ci"]
