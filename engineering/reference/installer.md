# The curl installer

`scripts/install.sh` is published with each release as `clast-install.sh`
(see [the release process](../implementation/release.md)). It installs the
release binary for this platform:

```sh
curl -fsSL https://github.com/procrastivity/clast/releases/latest/download/clast-install.sh | sh
```

The installer installs only the binary. It does not project clast into
a harness. Run `clast install` (every detected harness) or `clast
install <harness>` after it, as a separate step.

The installer does these steps:

1. It selects `clast-linux-amd64` or `clast-darwin-arm64` from `uname`.
   On any other platform it stops before it downloads anything.
2. It downloads that binary and `SHA256SUMS` from the same release.
3. It verifies the binary against its `SHA256SUMS` entry with
   `sha256sum`, or `shasum -a 256` when `sha256sum` is not available.
4. Only after the check passes, it writes the binary to a temporary file
   in the install directory and moves it into place. When the check
   fails, an existing `clast` stays unchanged.

These environment variables change what it fetches and where it writes:

| Variable | Default | Effect |
|---|---|---|
| `CLAST_VERSION` | empty | Empty fetches `releases/latest/download`. A tag such as `v0.1.0` fetches `releases/download/v0.1.0`. |
| `CLAST_BASE_URL` | `https://github.com/procrastivity/clast` | The repository to fetch from, for a fork or another owner. It must publish the same asset names. |
| `CLAST_INSTALL_DIR` | `~/.local/bin` | The directory that receives `clast`. |

## What the checksum protects

`SHA256SUMS` covers the two binaries, not the installer. `curl | sh`
runs the installer script before anything can verify it. So you trust
the GitHub release asset and its HTTPS delivery for the script. The
checksum then protects the binary download that the script does. When
that trust is not enough, download `clast-install.sh`, read it, and run
it from the file. Or download a binary and `SHA256SUMS` yourself and run
`sha256sum -c --ignore-missing SHA256SUMS`.

`scripts/release_install_test.go` covers the installer (see the release
process). The reader-facing install steps are in
[Install clast](../../docs/getting-started/install.md).
