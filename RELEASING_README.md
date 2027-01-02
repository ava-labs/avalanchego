# AvalancheGo Release Guide

This document covers the complete release process for AvalancheGo and its integrated components (Coreth and Subnet-EVM).

## Overview

AvalancheGo is a monorepo which contains:

- **AvalancheGo** - The main Avalanche node implementation
- **Coreth** (in [graft/coreth/](graft/coreth/)) - C-Chain types, params and precompiles used by the [C-Chain VM](vms/evm/imp/cchain/), compiled into AvalancheGo
- **Subnet-EVM** (in [graft/subnet-evm/](graft/subnet-evm/)) - Subnet-EVM plugin, released as a separate binary

For the rationale behind the multi-module tagging process, see [Multi-Module Release Strategy](docs/design/multi-module-release.md).

### Versioning Strategy

All components follow aligned versioning:

- Same version number - When AvalancheGo releases v1.15.0, Subnet-EVM is also v1.15.0
- Coordinated tags - Each release creates tags for the main module and all submodules (e.g., `v1.15.0`, `graft/evm/v1.15.0`, `graft/coreth/v1.15.0`, `graft/subnet-evm/v1.15.0`)

The minor version increases with every network upgrade on a production network, Fuji or Mainnet. Once the upgrade activates, nodes on that network reject peers with an older minor version, because those peers don't support it.

A release candidate's `require` directives name the final version, so `go get` can't resolve it outside this repository until the release is tagged.

## Release Procedure

1. [Set the version](#1-set-the-version) on master.
1. [Tag release candidates](#2-tag-release-candidates) until one passes testing.
1. [Tag the release](#3-tag-the-release).

The commands below use these variables:

```bash
export PREVIOUS_VERSION=v1.15.5
export VERSION=v1.15.6
export VERSION_RC="$VERSION-rc.0"
```

### 1. Set the Version

Increase the minor version if this release schedules a network upgrade on Fuji or Mainnet. Otherwise, increase the patch version.

Create a branch:

```bash
git fetch origin master --tags
git checkout -b "release-$VERSION" origin/master
```

Make the [patch version](#patch-version) or [minor version](#minor-version) changes, then merge them to master:

```bash
git commit -S -a -m "chore: set version to $VERSION"
git push -u origin "release-$VERSION"
gh pr create --repo github.com/ava-labs/avalanchego --base master --title "chore: set version to $VERSION"
gh pr checks --watch
gh pr merge "release-$VERSION" --squash --subject "chore: set version to $VERSION"
```

#### Patch Version

1. In [`version/constants.go`](version/constants.go), set `Current` to `$VERSION`.

1. Set [`version/current.txt`](version/current.txt) to `$VERSION`.

1. In [`version/compatibility.json`](version/compatibility.json), add `$VERSION` to the list for the current `RPCChainVMProtocol`.

1. Update the submodule require directives:

   ```bash
   ./scripts/run_task.sh tags-update-require-directives -- "$VERSION"
   ```

1. At the top of [`RELEASES.md`](RELEASES.md), add a section for `$VERSION`:

   ```markdown
   ## [$VERSION](https://github.com/ava-labs/avalanchego/releases/tag/$VERSION)

   ### Features

   ### APIs

   ### Configs

   ### Fixes
   ```

1. Move any release notes added since `$PREVIOUS_VERSION` was tagged into the new section:

   ```bash
   git diff "$PREVIOUS_VERSION" origin/master -- RELEASES.md
   ```

1. If the upgrade test is paused, restore the `upgrade` entry in [`.github/workflows/bazel.yml`](.github/workflows/bazel.yml) and delete its `TODO` comment.

#### Minor Version

Make the [patch version](#patch-version) changes, except for restoring the upgrade test. Then schedule the network upgrade:

1. In [`upgrade/upgrade.go`](upgrade/upgrade.go), set the upgrade's activation time in `Fuji` or `Mainnet`.

1. In [`version/constants.go`](version/constants.go), update the same network in `GetCompatibility`. Set `MinCompatible` to the old `MinCompatibleAfterUpgrade`, then set `MinCompatibleAfterUpgrade` to the new minor version.

1. If this release schedules the upgrade on Mainnet, activate it on local networks. In [`upgrade/upgrade.go`](upgrade/upgrade.go), set its time in `Default` to `InitiallyActiveTime`, then update any tests that pin the local upgrade schedule or genesis.

1. In [`scripts/tests.upgrade.sh`](scripts/tests.upgrade.sh), set `DEFAULT_VERSION` to `$VERSION` without the leading `v`, and update the comment above it.

1. Pause the upgrade test until `$VERSION` is published. In [`.github/workflows/bazel.yml`](.github/workflows/bazel.yml), remove the `upgrade` entry from the `monitored` job's `test_matrix`, along with the comma before it. Add this comment above `test_matrix:`, replacing `$VERSION`:

   ```yaml
   # TODO: Restore the upgrade entry once $VERSION is published:
   # {"name": "upgrade", "task": "bazel-test-upgrade", "network_owner": "avalanchego-upgrade"}
   ```

### 2. Tag Release Candidates

1. Tag a commit on master:

   ```bash
   git fetch origin master
   git checkout --detach origin/master  # or any other commit on master
   # Double check this is the expected commit
   git log -1
   ./scripts/run_task.sh tags-create -- "$VERSION_RC"
   ./scripts/run_task.sh tags-push -- "$VERSION_RC"
   ```

1. Deploy `$VERSION_RC` to canary nodes on Fuji and Mainnet, then to all nodes on both networks.

1. Monitor the nodes' logs and metrics. Look for crashes, stalled block production, and new errors or warnings compared to the previous version.

If testing finds a bug, merge the fix to master, increase the number at the end of `VERSION_RC`, and repeat this step.

### 3. Tag the Release

1. Tag the same commit as the release candidate that passed testing:

   ```bash
   git fetch origin --tags
   git checkout --detach "$VERSION_RC"
   ./scripts/run_task.sh tags-create -- "$VERSION"
   ./scripts/run_task.sh tags-push -- "$VERSION"
   ```

   Nodes on `$VERSION_RC` do not need to be redeployed.

1. Optionally, verify from a fresh directory that all submodules resolve to `$VERSION`:

   ```bash
   cd $(mktemp -d)
   go mod init test
   go get github.com/ava-labs/avalanchego@"$VERSION"
   go list -m all | grep avalanchego
   ```

1. Wait for the workflows that the tag triggered to finish:

   - `build-linux-binaries.yml` - Linux amd64/arm64 tarballs
   - `build-macos-release.yml` - macOS zip
   - `build-linux-packages.yml` - Linux RPM/DEB packages (`.deb`s are also published to S3)
   - `publish_docker_image.yml` - Docker images for linux/amd64 and linux/arm64:
     - `avaplatform/avalanchego:$VERSION`
     - `avaplatform/subnet-evm:$VERSION`
     - `avaplatform/bootstrap-monitor:$VERSION`

1. Download these binaries from the artifacts of the `build-linux-binaries.yml` and `build-macos-release.yml` runs:

   - `avalanchego-linux-amd64-$VERSION.tar.gz`
   - `avalanchego-linux-arm64-$VERSION.tar.gz`
   - `avalanchego-macos-$VERSION.zip`
   - `subnet-evm-linux-amd64-$VERSION.tar.gz`
   - `subnet-evm-linux-arm64-$VERSION.tar.gz`
   - `subnet-evm-macos-$VERSION.zip`

1. Create a [GitHub release](https://github.com/ava-labs/avalanchego/releases/new):

   1. Select tag `$VERSION`.
   1. Set the title to `$VERSION`.
   1. Copy the `$VERSION` section of [`RELEASES.md`](RELEASES.md) into the release notes, without its heading or any empty sections. End with the full changelog link:

      ```markdown
      **Full Changelog**: https://github.com/ava-labs/avalanchego/compare/$PREVIOUS_VERSION...$VERSION
      ```

   1. Attach the binaries.
   1. Check "Set as the latest release".
   1. Publish.

1. Pat yourself on the back for a job well done.

## RPC Chain VM Protocol Version

When the protocol version changes:

1. Update [`version/constants.go`](version/constants.go):

   ```go
   RPCChainVMProtocol uint = 47
   ```

2. Update [`version/compatibility.json`](version/compatibility.json):

   ```json
   "47": ["v1.15.2"]
   ```

   The version listed is `version.Current`.

To verify compatibility:

```bash
go test -run ^TestCurrentRPCChainVMCompatible$ github.com/ava-labs/avalanchego/version
```

## Development Tags

To share work-in-progress without merging to master:

1. On your branch, run `./scripts/run_task.sh tags-update-require-directives -- v0.0.0-mybranch`
2. Commit and push to your branch (tags must reference a commit reachable on the remote)
3. Run `./scripts/run_task.sh tags-create -- --no-sign v0.0.0-mybranch`
4. Run `./scripts/run_task.sh tags-push -- v0.0.0-mybranch`

External consumers can then `go get github.com/ava-labs/avalanchego@v0.0.0-mybranch`.

Do not merge these go.mod changes. [`check-require-directives`](#check-require-directives) accepts `v0.0.0-` versions so branch CI passes, but master must reference `version.Current`.

## Tagging Task Reference

### `tags-update-require-directives`

Updates `require` directives in all go.mod files to reference the specified version. Version must match `vX.Y.Z` or `vX.Y.Z-suffix`.

### `tags-create`

Creates signed tags for the main module and all submodules at the current commit. Pass `--no-sign` for unsigned tags (e.g., development tags).

### `tags-push`

Pushes tags for the main module and all submodules, then verifies all tags exist on the remote. Set `GIT_REMOTE` to override the default remote (`origin`).

### `tags-verify-remote`

Verifies that tags for the main module and all submodules exist on the remote. Automatically run at the end of `tags-push`, but can be run standalone to re-check.

### `check-require-directives`

Verifies that all internal module `require` directives reference the same version, and that it matches `version.Current` or is a [development tag](#development-tags). Runs in CI.

## Troubleshooting

### Partial Tag Creation

If `tags-create` fails after creating some tags (e.g. due to GPG signing error), the remaining tags won't exist. The script checks for existing tags before creating any, so re-running it will fail with details on which tags already exist.

To recover, delete the partially created tags and re-run:

```bash
# The error output lists existing tags. Delete them:
git tag -d v1.15.1 graft/evm/v1.15.1
# Then re-run:
./scripts/run_task.sh tags-create -- "$VERSION"
```

### Tag Push Failure

If `tags-push` fails partway through (e.g., network error), some tags may have been pushed while others haven't.

To recover, re-run the push — git push is idempotent for tags that already exist at the correct commit:

```bash
./scripts/run_task.sh tags-push -- "$VERSION"
```

### Wrong Commit Tagged

Never delete or move a tag that has been pushed. The Go module proxy and checksum database may have already recorded it permanently.

Use a new version instead:

- For a release candidate, increase the number at the end of `VERSION_RC` and [tag it](#2-tag-release-candidates).
- For a release, start over from [step 1](#1-set-the-version) with the next patch version.

### Require Directive Update Failure

If `tags-update-require-directives` fails partway through, some go.mod files may have been updated while others haven't. The consistency check will catch this:

```bash
./scripts/run_task.sh check-require-directives
```

To recover, re-run the update — it's idempotent:

```bash
./scripts/run_task.sh tags-update-require-directives -- <version>
```
