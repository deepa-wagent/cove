#!/bin/bash
set -euo pipefail

plist=apps/macos/Resources/Info.plist
tag="$GITHUB_REF_NAME"
[[ "$tag" == "v$(plutil -extract CoveReleaseVersion raw -o - "$plist")" ]]
dir="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cove-verify.XXXXXXXX")"
image="$dir/Cove-${tag#v}-arm64.dmg"
mount="$dir/mount"
mkdir "$mount"
gh api "repos/$GITHUB_REPOSITORY/releases/tags/$tag" > "$dir/release.json"
gh release download "$tag" --repo "$GITHUB_REPOSITORY" --dir "$dir" \
  --pattern "${image##*/}" --pattern "${image##*/}.sha256" --pattern update.json
RELEASE_DIR="$dir" node --input-type=module <<'JS'
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { selectReleaseAssets, verifyReleaseAssets } from "./scripts/sign-release.mjs";
const read = name => readFileSync(join(process.env.RELEASE_DIR, name));
const release = JSON.parse(read("release.json"));
const { GITHUB_REF_NAME: tag, GITHUB_REPOSITORY: repo } = process.env;
const files = new Map(selectReleaseAssets(release, tag).map(({ name }) => [name, read(name)]));
verifyReleaseAssets(release, tag, repo, files);
JS

spctl --assess --type open --context context:primary-signature "$image"
hdiutil attach -readonly -nobrowse -mountpoint "$mount" "$image" >/dev/null
trap 'hdiutil detach "$mount" >/dev/null' EXIT
app="$mount/Cove.app"
scripts/verify-macos-distribution.sh "$app" "$image"
for key in CoveReleaseVersion CFBundleVersion; do
  expected="$(plutil -extract "$key" raw -o - "$plist")"
  [[ "$(plutil -extract "$key" raw -o - "$app/Contents/Info.plist")" == "$expected" ]]
done
if plutil -extract CoveInsecureFileSecretStore raw -o - "$app/Contents/Info.plist" >/dev/null 2>&1; then
  echo "Published app contains a test Secret Store setting." >&2
  exit 1
fi
