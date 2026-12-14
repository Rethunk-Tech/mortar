#!/usr/bin/env bash
# rgit release hook (.rgit.toml): once release.yml has published the tag's release, rewrite the winget templates for it
# with bump.sh and commit them (rgit lands the commit). The PR to microsoft/winget-pkgs stays manual (docs/release.md).
# A rerun is a no-op once the templates carry the version.
set -euo pipefail
version=${RGIT_RELEASE_VERSION:?run by rgit release}
tag=${RGIT_RELEASE_TAG:?run by rgit release}
here=$(cd "$(dirname "$0")" && pwd)
cd "$here"
if [ "$(awk '/^PackageVersion:/{print $2}' RethunkTech.Mortar.yaml)" = "$version" ]; then
  exit 0
fi
until [ "$(gh release view "$tag" --repo Rethunk-Tech/mortar --json isDraft --jq .isDraft 2>/dev/null)" = false ]; do
  echo "release.sh: waiting for the $tag release to publish" >&2
  sleep 30
done
./bump.sh "$version" >&2
git add -- ./*.yaml
git commit -q -m "chore(winget): templates for $tag" -- ./*.yaml
