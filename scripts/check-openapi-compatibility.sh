#!/bin/sh
set -eu

spec=${OPENAPI_SPEC:-api/openapi.yaml}
base_ref=${OPENAPI_BASE_REF:-origin/main}
format=${OPENAPI_FORMAT:-text}

if ! git rev-parse --verify "${base_ref}^{commit}" >/dev/null 2>&1; then
  echo "OpenAPI base ref does not exist: ${base_ref}" >&2
  exit 2
fi

if ! git cat-file -e "${base_ref}:${spec}" 2>/dev/null; then
  echo "No OpenAPI contract exists at ${base_ref}:${spec}; accepting this initial baseline."
  exit 0
fi

base_spec=$(mktemp "${TMPDIR:-/tmp}/kybern-openapi-base.XXXXXX")
trap 'rm -f "$base_spec"' EXIT HUP INT TERM
git show "${base_ref}:${spec}" >"$base_spec"

go tool oasdiff breaking \
  --allow-external-refs=false \
  --fail-on ERR \
  --err-ignore api/openapi-compatibility-exceptions.txt \
  --format "$format" \
  "$base_spec" \
  "$spec"
