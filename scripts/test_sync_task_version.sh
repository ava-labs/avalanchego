#!/usr/bin/env bash

# Verify that Task version synchronization regenerates the checked-in archive
# checksums. Use a local copy of setup_task.sh and a local checksum fixture so
# this test does not modify the worktree or depend on GitHub availability.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
setup_task_source="${repo_root}/scripts/setup_task.sh"
sync_task_checksums="${repo_root}/scripts/sync_task_checksums.sh"

workdir="$(mktemp -d)"
trap 'rm -rf "${workdir}"' EXIT
setup_task="${workdir}/setup_task.sh"
cp "${setup_task_source}" "${setup_task}"

checksums="${workdir}/task_checksums.txt"
cat >"${checksums}" <<'EOF'
85d2d96c2380b33d7855b07b3f7a20dc7ca0eda999a26efa0fb5f6f32b366cd7  task_darwin_arm64.tar.gz
a54a408f6861ff921f6e87774180db31bacd8c1e7c944ca696db9fea49a82fc7  task_linux_amd64.tar.gz
e3ad19101493a0112e1f22ae8ccc54bf03e533b1076a0ca1e6c782a09ad2e588  task_linux_arm64.tar.gz
EOF

perl -0pi -e 's/(v3\.53\.1:task_(?:darwin|linux)_(?:amd64|arm64)\.tar\.gz\) echo )[0-9a-f]{64}/$1 . ("0" x 64)/ge' "${setup_task}"
if ! grep -q 'echo 0\{64\}' "${setup_task}"; then
  echo "failed to replace Task archive checksums" >&2
  exit 1
fi

"${sync_task_checksums}" v3.53.1 "file://${checksums}" "${setup_task}"
if ! cmp -s "${setup_task_source}" "${setup_task}"; then
  echo "Task version synchronization did not restore the archive checksums" >&2
  exit 1
fi

echo "sync_task_version tests passed"
