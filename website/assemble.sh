#!/usr/bin/env bash
# Assemble the VitePress src trees (en + zh) from the repository's
# Markdown files. Idempotent: wipes src/ first, then copies.
#
# Build-time link adaptation (source docs are never modified):
# - docs' line-1 language-switch links point at the other locale's file;
#   rewrite them to the absolute counterpart page in the site.
# - zh root files link ./LICENSE, which is not part of the site; rewrite
#   to the GitHub blob URL.
set -euo pipefail

cd "$(dirname "$0")"
repo=".."
src="src"

rm -rf "$src"
mkdir -p "$src/en/docs" "$src/zh/docs" landing/en landing/zh

# English tree: docs (skip zh counterparts), community files, landing.
for f in "$repo"/docs/*.md; do
  [ -e "$f" ] || continue
  case "$f" in *.zh-CN.md) continue ;; esac
  base="$(basename "$f")"
  cp "$f" "$src/en/docs/$base"
done
for f in CHANGELOG.md CONTRIBUTING.md SECURITY.md CODE_OF_CONDUCT.md; do
  cp "$repo/$f" "$src/en/"
done
cp landing/en/index.md "$src/en/index.md"

# Chinese tree: zh docs, zh community files (README stays out), landing.
for f in "$repo"/docs/*.zh-CN.md; do
  [ -e "$f" ] || continue
  cp "$f" "$src/zh/docs/"
done
for f in "$repo"/*.zh-CN.md; do
  base="$(basename "$f")"
  [ "$base" = "README.zh-CN.md" ] && continue
  cp "$f" "$src/zh/"
done
cp landing/zh/index.md "$src/zh/index.md"

# Static assets (screenshots) are shared by both locale trees: VitePress
# serves the srcDir's public/ directory once at the site root, so one
# copy covers /en and /zh alike.
mkdir -p "$src/public"
cp -r "$repo/website/static/." "$src/public/"

# Link adaptation.
# en docs: "switch to Chinese" links (./x.zh-CN.md) -> zh site page.
sed -i -E 's#\]\((\./)?([A-Za-z0-9-]+)\.zh-CN\.md\)#](/zh/docs/\2.zh-CN)#g' "$src"/en/docs/*.md
# zh docs: links to English counterparts (./x.md) -> en site page.
sed -i -E 's#\]\((\./)?([A-Za-z0-9-]+)\.md\)#](/docs/\2)#g' "$src"/zh/docs/*.md
# zh root files: LICENSE is not in the site; point at the repo blob.
sed -i 's#](LICENSE)#](https://github.com/springeye/opentunnel-go/blob/main/LICENSE)#g' "$src"/zh/*.md
# en root files: same for ./LICENSE links.
sed -i 's#](LICENSE)#](https://github.com/springeye/opentunnel-go/blob/main/LICENSE)#g' "$src"/en/*.md
# docs pointing back at the repo README: link the GitHub blob instead.
sed -i 's#](\.\./README\.md)#](https://github.com/springeye/opentunnel-go/blob/main/README.md)#g' "$src"/en/docs/*.md
sed -i 's#](\.\./README\.zh-CN\.md)#](https://github.com/springeye/opentunnel-go/blob/main/README.zh-CN.md)#g' "$src"/zh/docs/*.md

echo "assembled: $(find "$src" -name '*.md' | wc -l) markdown files"
