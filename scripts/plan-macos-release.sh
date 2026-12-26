#!/bin/bash
set -euo pipefail

if [[ "$GITHUB_EVENT_NAME" == workflow_dispatch ]]; then
  echo build
  exit 0
fi
[[ "$GITHUB_EVENT_NAME" == push && "$GITHUB_REF" == "refs/tags/$GITHUB_REF_NAME" ]]

# A tag created by publishing a local build can already have a release.
# Only an explicit null from a readable repository means the tag is new.
gh api graphql -f owner="${GITHUB_REPOSITORY%/*}" -f repo="${GITHUB_REPOSITORY#*/}" \
  -f tag="$GITHUB_REF_NAME" -f query='
    query($owner: String!, $repo: String!, $tag: String!) {
      repository(owner: $owner, name: $repo) { release(tagName: $tag) { tagName isDraft } }
    }' |
  jq -er --arg tag "$GITHUB_REF_NAME" '
    if .errors or (.data.repository | has("release") | not) then error("Cannot inspect release")
    elif .data.repository.release == null then "build"
    elif (.data.repository.release | .tagName == $tag and .isDraft == false) then "verify"
    else error("Unexpected release or existing draft. Inspect it before continuing.") end'
