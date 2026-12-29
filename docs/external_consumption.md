# Depending on AvalancheGo Modules

AvalancheGo consists of multiple Go modules that must be consumed
together:

| Module | Import Path |
|--------|-------------|
| Main | `github.com/ava-labs/avalanchego` |
| EVM | `github.com/ava-labs/avalanchego/graft/evm` |
| Simplex | `github.com/ava-labs/avalanchego/graft/simplex` |
| Subnet-EVM | `github.com/ava-labs/avalanchego/graft/subnet-evm` |

For the rationale behind this document, see [Multi-Module Release
Strategy](design/multi-module-release.md).

## Depending on a Released Version

For tagged releases, simply use `go get`:

```bash
VERSION=vX.Y.Z # Replace with the release to depend on
go get "github.com/ava-labs/avalanchego@$VERSION"
```

All submodules automatically resolve to matching versions:

```bash
$ go list -m all | grep avalanchego
github.com/ava-labs/avalanchego $VERSION
github.com/ava-labs/avalanchego/graft/evm $VERSION
github.com/ava-labs/avalanchego/graft/simplex $VERSION
github.com/ava-labs/avalanchego/graft/subnet-evm $VERSION
```

## Depending on Development Tags

For pre-release testing, developers with the necessary permissions can
publish development tags (e.g., `v0.0.0-myfeature`). These can be
consumed the same way as release versions:

```bash
go get github.com/ava-labs/avalanchego@v0.0.0-myfeature
```

Development tags provide the same automatic submodule resolution as
release tags. For instructions on creating development tags, see
[Development Tags](../RELEASING_README.md#development-tags).

## Local Development with Replace Directives

To develop against a local clone of avalanchego (e.g., testing
unreleased changes), add `replace` directives to your project's
`go.mod`:

```go
replace (
    github.com/ava-labs/avalanchego => /path/to/avalanchego
    github.com/ava-labs/avalanchego/graft/evm => /path/to/avalanchego/graft/evm
    github.com/ava-labs/avalanchego/graft/simplex => /path/to/avalanchego/graft/simplex
    github.com/ava-labs/avalanchego/graft/subnet-evm => /path/to/avalanchego/graft/subnet-evm
)
```

This bypasses Go's module proxy entirely - all avalanchego imports
resolve directly to your local filesystem. Changes to the local clone
are picked up immediately without any version coordination.

**Important:** Remove these directives before committing. Replace
directives are ignored when your module is consumed as a dependency,
so they won't affect downstream users, but they can cause confusion
if left in committed code.

## Why Raw Commits Don't Work

Fetching multiple modules at the same commit via `go get
module@commit` does not work reliably due to Go's [Minimal Version
Selection (MVS)](https://research.swtch.com/vgo-mvs) algorithm.

When you run `go get github.com/ava-labs/avalanchego@abc123`, Go
creates a pseudo-version like `v0.0.0-20240115120000-abc123`. However,
each module's `go.mod` contains `require` directives pointing to
tagged versions (e.g., `require github.com/ava-labs/avalanchego v1.14.0`).

MVS selects the **maximum** version across all requirements. Since
pseudo-versions starting with `v0.0.0` compare lower than any tagged
release in semver ordering, MVS will select the tagged version from
the internal `require` directive rather than your pseudo-version.

The result: mismatched module versions where some resolve to your
target commit and others resolve to older tagged releases.

Use [development tags](../RELEASING_README.md#development-tags) instead - they
ensure all modules resolve to coordinated versions because the
internal `require` directives are updated to match before tagging.
