#!/usr/bin/env bash
# CI gate: every frontend template's ErrorBoundary (+ its test) must be
# BYTE-IDENTICAL to the canonical copy in shared/error-boundary/. Run from repo root.
#
# Drift remediation: cp shared/error-boundary/ErrorBoundary{,.test}.tsx <template>/src/components/
set -euo pipefail
cd "$(dirname "$0")/.."

drift=0
for d in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  for f in ErrorBoundary.tsx ErrorBoundary.test.tsx; do
    if ! cmp -s "shared/error-boundary/$f" "$d/src/components/$f"; then
      echo "DRIFT in $d/src/components/$f vs shared/error-boundary/$f:"
      diff -u "shared/error-boundary/$f" "$d/src/components/$f" || true
      drift=1
    fi
  done
  if ! grep -q '<ErrorBoundary>' "$d/src/main.tsx"; then
    echo "error: $d/src/main.tsx does not mount <ErrorBoundary> at the top level"
    drift=1
  fi
done
if [[ $drift -ne 0 ]]; then exit 1; fi
echo "All vendored ErrorBoundary copies are byte-identical and mounted."
