# kit-ci

`kit-ci` runs integration tests against ephemeral
[kit](https://github.com/openshift-eng/kubernetes-integration-testing)
clusters.

It takes a release payload, finds the
[openshift-tests-extension](https://github.com/openshift-eng/openshift-tests-extension)
(OTE) binaries its components ship, creates the clusters those tests
need through the kit daemon, runs the tests and reports the results.

kit-ci is a *consumer* of kit, not part of it: it lives in its own
repository and talks to the daemon through the public
`kubernetes-integration-testing/daemon` module.

## Status

Early development. Nothing works yet beyond the command skeleton.

## Build

```bash
make build
bin/kit-ci version
```

`make verify` runs the linter, the tests and the dependency check, the
same way CI does.
