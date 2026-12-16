#!/usr/bin/env bash
set -euo pipefail
script="$(dirname "$0")/release-images.sh"
log=$(mktemp)
trap 'rm -f "$log"' EXIT
export log
# Exercise the publish decision without contacting any registry.
docker() {
  case "$3" in
    inspect)
      if [[ "$4" == *incomplete* ]]; then
        echo '{"manifests":[{"platform":{"os":"linux","architecture":"amd64"}},{"platform":{"os":"unknown","architecture":"unknown"}}]}'
      else
        echo '{"manifests":[{"platform":{"os":"linux","architecture":"amd64"}},{"platform":{"os":"linux","architecture":"arm64"}}]}'
      fi ;;
    create) echo "$5 $6" >>"$log" ;;
    *) return 1 ;;
  esac
}
export -f docker
a="sha256:$(printf '%064d' 1)"
b="sha256:$(printf '%064d' 2)"
for tag in v2.0.0-rc.1 v2.0.0-beta.2 v2.0.0-alpha.0; do
  bash "$script" "$tag" backend "$a" console "$b"
done
for tag in v2.0.0-rc v02.0.0 v2.0 vlatest v2.0.0-rc.01; do
  if bash "$script" "$tag" backend "$a" console "$b"; then exit 1; fi
done
if bash "$script" v2.0.0 backend "$a" incomplete "$b"; then exit 1; fi
if bash "$script" v2.0.0 backend "$a" console invalid; then exit 1; fi
[[ ! -s "$log" ]]
bash "$script" v2.0.0 backend "$a" console "$b"
diff -u <(printf 'backend:latest backend@%s\nconsole:latest console@%s\n' "$a" "$b") "$log"
