# Releases

There are none yet. `.github/workflows/release.yml` makes one when a version tag is pushed, as a **draft** for a person to publish. It hasn't run.

## Installing

```bash
sh install.sh v0.1.0
```

`install.sh` checks with cosign that this repository's release workflow signed the checksums, then checks the binary against them. On Debian or Ubuntu, download the `.deb` with `SHA256SUMS` and its bundle, check them the same way, and `sudo dpkg -i` it.

## Checking a release with llmnet

Download every release file except `model.sig` into an empty folder, and `model.sig` somewhere else:

```bash
llmnet verify --bundle model.sig \
  --identity https://github.com/pclarytx10/llmnet/.github/workflows/release.yml@refs/tags/v0.1.0 \
  --issuer https://token.actions.githubusercontent.com  release-folder
```

## Rebuilding

The same commit, version and Go release give the same binaries:

```bash
git checkout v0.1.0
sh scripts/build.sh 0.1.0 dist
sha256sum dist/*
```

`go version -m dist/llmnet-linux-amd64` shows the Go release a binary was built with. macOS binaries can only be rebuilt on macOS, and depend on the Xcode version too.
