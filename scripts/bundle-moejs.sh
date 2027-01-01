#!/usr/bin/env bash
set -euo pipefail

case ${1:---embed} in
  --embed|--check-embed) mode=${1:---embed} ;;
  *) echo "Usage: $0 [--embed|--check-embed]" >&2; exit 2 ;;
esac
if [[ $(bun --version) != 1.4.2 ]]; then
  echo 'Bundling the embedded guest requires Bun 1.4.2.' >&2
  exit 1
fi
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
out="$root/internal/guest"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$root/js"
bun --no-env-file install --frozen-lockfile
bun --no-env-file build main.js --target=browser --format=esm \
  --minify-syntax --minify-whitespace --external 'node:*' --outfile "$tmp/guest.mjs"
if ! grep -Fq 'await import(req.module)' "$tmp/guest.mjs"; then
  echo 'User module import must remain a runtime import for moejs.' >&2
  exit 1
fi
bun --no-env-file "$root/scripts/modules.js" "$tmp/guest.mjs" | gofmt > "$tmp/modules.go"
if [[ $mode == --embed ]]; then
  gzip -n -9 -c "$tmp/guest.mjs" > "$tmp/guest.js.gz"
  mv "$tmp/guest.js.gz" "$tmp/modules.go" "$out/"
else
  gzip -dc "$out/guest.js.gz" | cmp - "$tmp/guest.mjs"
  cmp "$out/modules.go" "$tmp/modules.go"
fi
