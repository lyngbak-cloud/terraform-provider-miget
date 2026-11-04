#!/usr/bin/env bash
set -euo pipefail

out="${1:?usage: miget-tree.sh <outdir>}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
repo="$(cd "$(dirname "$0")/.." && pwd)"

edit() {
  local expr="$1" file="$2" tmp
  tmp="$(mktemp)"
  sed -e "$expr" "$file" > "$tmp"
  cat "$tmp" > "$file"
  rm -f "$tmp"
}

swap='s/between-lyngbak-and-miget/@@SLUG@@/g; s/lyngbak-cloud/@@ORG@@/g; s/lyngbak/@@A@@/g; s/miget/lyngbak/g; s/@@A@@/miget/g; s/@@ORG@@/lyngbak-cloud/g; s/@@SLUG@@/between-lyngbak-and-miget/g'
rename='s#lyngbak-cloud/lyngbak#lyngbak-cloud/miget#g; s/lyngbak_/miget_/g; s/provider "lyngbak"/provider "miget"/g; s/^\( *\)lyngbak = {/\1miget = {/'

git -C "$repo" archive HEAD | tar -x -C "$out"

edit 's/providerType = "lyngbak"/providerType = "miget"/' "$out/main.go"
grep -q 'providerType = "miget"' "$out/main.go" || exit 1

find "$out/examples" -type f | while read -r f; do edit "$rename" "$f"; done
find "$out/examples" -depth -type d -name 'lyngbak_*' | while read -r d; do
  mv "$d" "$(dirname "$d")/miget_${d##*/lyngbak_}"
done

find "$out/templates" -type f | while read -r f; do edit "$swap" "$f"; done
edit "$swap" "$out/README.md"

edit 's/^project_name: terraform-provider-lyngbak$/project_name: terraform-provider-miget/' "$out/.goreleaser.yml"
grep -q '^project_name: terraform-provider-miget$' "$out/.goreleaser.yml" || exit 1
edit 's/--provider-name lyngbak/--provider-name miget/; s/-o terraform-provider-lyngbak/-o terraform-provider-miget/' "$out/Makefile"
grep -q -- '--provider-name miget' "$out/Makefile" || exit 1
grep -q -- '-o terraform-provider-miget' "$out/Makefile" || exit 1

rm -f "$out/.github/workflows/mirror-miget.yml"
rm -rf "$out/docs"

(cd "$out" && go tool tfplugindocs generate --provider-name miget)
