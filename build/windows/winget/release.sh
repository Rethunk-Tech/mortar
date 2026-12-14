#!/usr/bin/env bash
# rgit release hook (.rgit.toml): once release.yml has published the tag's release, rewrite the winget templates for it
# with bump.sh and commit them (rgit lands the commit). The PR to microsoft/winget-pkgs stays manual (docs/release.md).
# A rerun is a no-op once the templates carry the version.
set -euo pipefail
version=${RGIT_RELEASE_VERSION:?run by rgit release}
tag=${RGIT_RELEASE_TAG:?run by rgit release}
: "${RGIT_RELEASE_SHA:?run by rgit release}"
here=$(cd "$(dirname "$0")" && pwd)
cd "$here"
if [ "$(awk '/^PackageVersion:/{print $2}' RethunkTech.Mortar.yaml)" = "$version" ]; then
  exit 0
fi
# The tag's release run publishes the release; watch it (bounded) rather than poll the release.
repo=Rethunk-Tech/mortar
run=
for _ in $(seq 20); do
  run=$(gh run list -R "$repo" --workflow release.yml --commit "$RGIT_RELEASE_SHA" --limit 1 --json databaseId --jq '.[0].databaseId // empty')
  [ -n "$run" ] && break
  sleep 15
done
[ -n "$run" ] || { echo "release.sh: no release.yml run for $tag after 5 minutes" >&2; exit 1; }
timeout 3h gh run watch -R "$repo" "$run" --exit-status >/dev/null || { echo "release.sh: release run $run failed or did not finish in 3h" >&2; exit 1; }
./bump.sh "$version" >&2
git add -- ./*.yaml
git commit -q -m "chore(winget): templates for $tag" -- ./*.yaml
