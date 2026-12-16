#!/usr/bin/env bash
# Classify the exact Git ref before any registry operation. Only stable versions
# may advance latest, and only once both immutable manifests are complete.
set -euo pipefail

tag=${1:?expected a version tag}
version='(0|[1-9][0-9]*)'
if [[ "$tag" =~ ^v$version\.$version\.$version$ ]]; then
  channel=stable
elif [[ "$tag" =~ ^v$version\.$version\.$version-(alpha|beta|rc)\.$version$ ]]; then
  channel=prerelease
else
  echo 'Expected vX.Y.Z or vX.Y.Z-{alpha,beta,rc}.N' >&2
  exit 1
fi
echo "$channel"
if [[ $# == 1 ]]; then
  exit 0
fi

[[ $# == 5 ]] || exit 1
images=("$2" "$4")
digests=("$3" "$5")
for index in 0 1; do
  image=${images[$index]}
  digest=${digests[$index]}
  [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
  docker buildx imagetools inspect "$image@$digest" --raw |
    jq -e '[.manifests[].platform | select(.os=="linux") | .architecture] | contains(["amd64","arm64"])' >/dev/null
  echo "$image:$tag verified at $digest (linux/amd64, linux/arm64)"
done

if [[ "$channel" == stable ]]; then
  for index in 0 1; do
    image=${images[$index]}
    docker buildx imagetools create --tag "$image:latest" "$image@${digests[$index]}"
  done
fi
