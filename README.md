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

Early development. kit-ci finds the test binaries a payload carries,
lists the tests they advertise and runs the suites that select them;
the kit environment those tests need comes next.

## Configuration

A run is described by a `kit-ci.yaml` committed next to the tests:

```yaml
version: v1

release: quay.io/openshift-release-dev/ocp-release:4.20.0-x86_64

sources:
  - component: machine-config-operator
```

`sources` is explicit on purpose: the release is never combed for
tests, only the components named here are read. Each entry names one
of

- `component`, a component of the release payload, named as its tag in
  the payload's image references,
- `image`, a container image used directly, without a payload, which is
  what a pull request job has at hand, or
- `binary`, a test binary already on the local filesystem.

Inside an image, kit-ci locates the test binary by convention: at the
filesystem root or in `/usr/bin`, with a name ending in `-ext` or
`-tests`, optionally gzipped. That covers every extension the payload
ships today. A source that needs something else declares `path`
explicitly, and the convention is not consulted.

The command line patches the file, which is how a CI job aims a
committed configuration at the payload it just built:

```bash
kit-ci payload extract --release "$PAYLOAD"            # same sources, new payload
kit-ci payload extract --component machine-config-operator  # replaces the sources
kit-ci payload extract --component mco,cluster-node-tuning-operator  # several, comma-separated or repeated
kit-ci payload extract --image quay.io/mco/mco:pr-123
kit-ci payload extract --binary ./bin/machine-config-tests-ext
```

## Commands

```bash
kit-ci payload references --release "$PAYLOAD"   # the components a payload ships
kit-ci payload extract                           # the test binaries of the configured sources
kit-ci list                                      # the tests those binaries advertise
kit-ci list -o wide                              # with their component and lifecycle
kit-ci list -o json                              # with everything kit-ci reads about them
```

Every binary is asked to identify itself before it is asked for its
tests: finding one by name is a guess, and `info` is where the guess
is confirmed. A file that was picked up but turns out not to be a test
extension is reported there, not at run time.

## Running

```bash
kit-ci run openshift/machine-config-operator/integration  # the tests a suite selects
kit-ci run openshift/kit --parallel-groups 2               # several groups at once
```

A suite's tests are split into the groups they declare — the
`kit.group` tag, or a `kit.group:<name>` label, which is what a
ginkgo-built spec carries without glue code — and each group is one
execution: one `run-test`
invocation per extension, with the concurrency the suite declares and
the timeout it asks for. The tests of a group share what their setup
builds, normally one cluster. Any test in a group may declare
`kit.group.serial` — as a label, or as the tag, `false` being the only
no — and the whole group then runs one test at a time: a constraint, which wins
over the suite's concurrency. A group is one provider's, and a group
reaching across two providers' tests is refused rather than silently
split into two clusters. Tests that declare no group run together in
the suite's default group.

A group the suite declares no concurrency for takes
`--parallel-tests`, which defaults to one: the extension's own
default is ten, which is a lot to do to a cluster nobody asked. How
many groups run at once, which is what bounds how many clusters exist
at once, is `--parallel-groups`.

The results are reconciled against what was selected: a test that
never answered — a process that died mid-group — is reported as failed
with the reason, not left out. Failures of `informing` tests are
reported but do not fail the run; anything else does.

Every run writes a JUnit XML report to `artifacts/junit/`
(`--junit-dir`), with all its tests in one test suite named
`openshift-integration` (`--junit-testsuite`, or `junitTestSuite` in
the configuration).

Extracted binaries are decompressed, made executable and kept in
`~/.local/share/openshift-kit-ci/cache`, keyed by the digest of the
image they came from, so a payload is downloaded once. `--no-cache`
extracts into a throwaway directory instead.

Credentials come from `--pull-secret`, then `$REGISTRY_AUTH_FILE`, then
the ambient docker configuration.

## Build

```bash
make build
bin/kit-ci version
```

`make verify` runs the linter, the tests and the dependency check, the
same way CI does.

`make image` builds the harness image: just kit-ci on a minimal
runtime. The `oc` the test extensions shell out to is not baked in —
it is a branded binary, so a run takes it from the payload under test
instead, like every other input. `make image-dev` builds the same
runtime around a locally built binary, for iterating without
compiling inside the container.
