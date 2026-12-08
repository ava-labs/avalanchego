#!/usr/bin/env bash

set -euo pipefail

AVALANCHE_PATH="$(cd "$( dirname "${BASH_SOURCE[0]}" )"; cd .. && pwd )"

# A tool that conflicts with the shared module has its own at tools/external/<tool>.
MODFILE="${AVALANCHE_PATH}/tools/external/${1:-}/go.mod"
[[ -f "${MODFILE}" ]] || MODFILE="${AVALANCHE_PATH}/tools/external/go.mod"

# GOWORK=off is required because -modfile is incompatible with workspace mode,
# and even -C doesn't help since Go walks up the tree to find go.work.
GOWORK=off go tool -modfile="${MODFILE}" "${@}"
