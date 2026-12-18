# Install clast

**Date**: 2026-12-17

## What you will build

At the end, the `clast` binary is on your `PATH`, and clast is projected into
your agent harness, so it can capture your sessions.

## Prerequisites

- Linux on amd64, or macOS on arm64. Release binaries exist for these two
  platforms only.
- For the curl installer: `curl`, and `sha256sum` or `shasum`.
- For the Nix method: Nix with flakes.

## Steps

### 1. Install the binary with the curl installer

Run the release installer:

```sh
curl -fsSL https://github.com/procrastivity/clast/releases/latest/download/clast-install.sh | sh
```

The installer downloads the binary for your platform and checks it against
the release's `SHA256SUMS` before it writes anything. It installs `clast` to
`~/.local/bin`. Make sure that directory is on your `PATH`.

To pin a release, set `CLAST_VERSION` to its tag. To install somewhere else,
set `CLAST_INSTALL_DIR`:

```sh
curl -fsSL https://github.com/procrastivity/clast/releases/latest/download/clast-install.sh \
  | CLAST_VERSION=v0.2.2 CLAST_INSTALL_DIR="$HOME/bin" sh
```

The checksum protects the binary, not the installer script. When you want to
read the script first, download `clast-install.sh` and run it from the file.
[The curl installer](../../engineering/reference/installer.md) reference
gives every variable and what the checksum protects.

### 1 (alternative). Install the binary with Nix

Install the latest release:

```sh
nix profile add 'github:procrastivity/clast/stable'
```

To pin one release, use its `bin-vX.Y.Z` tag, for example
`github:procrastivity/clast/bin-v0.1.0`. To follow `main` between releases,
use `github:procrastivity/clast/unstable`. An `unstable` pin stops working
when its build is pruned, so pin `stable` or a `bin-vX.Y.Z` tag when a pin
must last. [The release process](../../engineering/implementation/release.md)
describes each track.

### 2. Check the binary

```sh
clast version
```

It prints the version, the commit and the build date.

### 3. Project clast into your harness

```sh
clast install              # every detected harness
clast install claude-code  # one harness
```

For Claude Code, this writes the wake, brief and retro skills and adds the
SessionStart hook that captures sessions.

### 4. Register a project

In each repository that you want clast to know, run:

```sh
clast init
```

## What you learned

- The curl installer and Nix install the same release binary.
- `clast install` projects clast into a harness, as a separate step.
- `clast init` registers a clone, so capture can file its sessions under a
  project.

## Next steps

- Run `clast doctor` to check the install and the projection.
- Read [the clast CLI](../../engineering/reference/cli.md) for every verb.
