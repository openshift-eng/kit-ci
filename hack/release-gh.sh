#!/bin/bash
set -eu

# Releases the binaries of a commit as a GitHub release, the way kit
# does — with one difference: kit anchors its release on the published
# controller image, and kit-ci has no image to answer for, so the
# anchor is the commit itself.

RELEASE_TAG="${RELEASE_TAG:-latest}"
PLATFORMS="${PLATFORMS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64}"
DRY_RUN="${DRY_RUN:-false}"
REPO="${GITHUB_REPOSITORY:-openshift-eng/kit-ci}"
COMMIT_SHA="${COMMIT_SHA:-${GITHUB_SHA:-$(git rev-parse origin/main)}}"

for cmd in go git; do
    if ! command -v "$cmd" >/dev/null 2>&1; then
        echo "error: $cmd is required but not found" >&2
        exit 1
    fi
done
if [ "$DRY_RUN" != "true" ] && ! command -v gh >/dev/null 2>&1; then
    echo "error: gh is required but not found" >&2
    exit 1
fi

TAG_SHA=$(git rev-parse "refs/tags/${RELEASE_TAG}" 2>/dev/null || echo "none")
if [ "$TAG_SHA" = "$COMMIT_SHA" ]; then
    echo "Release is already up to date, nothing to do."
    exit 0
fi

WORKTREE=$(mktemp -d)
cleanup() { git worktree remove --force "$WORKTREE" 2>/dev/null || true; }
trap cleanup EXIT

echo "Creating worktree at ${WORKTREE} for commit ${COMMIT_SHA}..."
git worktree add --detach "$WORKTREE" "$COMMIT_SHA"

echo "Building kit-ci for: ${PLATFORMS}"
for platform in $PLATFORMS; do
    os="${platform%/*}"
    arch="${platform#*/}"
    output="${WORKTREE}/bin/kit-ci-${os}-${arch}"
    echo "  ${platform} -> kit-ci-${os}-${arch}"
    pushd "$WORKTREE" >/dev/null
    TARGETS=kit-ci GOOS="$os" GOARCH="$arch" hack/build.sh
    mv bin/kit-ci "$output"
    popd >/dev/null
done

if [ "$DRY_RUN" = "true" ]; then
    echo "Dry run: skipping release creation"
    ls -lh "${WORKTREE}"/bin/kit-ci-*
    exit 0
fi

echo "Updating release ${RELEASE_TAG}..."
gh release delete "$RELEASE_TAG" --repo "$REPO" --yes --cleanup-tag 2>/dev/null || true

gh release create "$RELEASE_TAG" \
    --repo "$REPO" \
    --target "$COMMIT_SHA" \
    --title "Latest" \
    --notes "Automated release of the latest main.

**Commit:** \`${COMMIT_SHA}\`" \
    "${WORKTREE}"/bin/kit-ci-*

echo "Release ${RELEASE_TAG} created."
