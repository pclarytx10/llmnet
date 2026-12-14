# Security review package

For the outside review that Gate B requires. Read with the [threat model](threat-model.md), the [design](design.md) and [what llmnet checks](trust.md). Nothing here has been reviewed outside the project.

## What we ask

In order of what matters most:

1. **Approval.** Can anything limited to MCP cause an install or removal without a person? In higher security, can anything running as the user?
2. **The install path.** Can bytes that no trusted signature covers, or a file type that runs code, end up in the store?
3. **The daemon's API** in higher security, where any local user can connect.
4. **Parsers and their sandbox.**
5. **What reaches an agent** through tool results.

## Architecture

```
agent ──stdio──► llmnet mcp ─┐
                             ├─gRPC, Unix socket──► llmnet daemon ──► quarantine ──► store
person ───────► llmnet (CLI) ┘                        │    │
                      approve: terminal, window,      │    └─► parser child (no network or files)
                      sudo or system dialog           └─► BitTorrent peers, web seeds, Hugging Face
```

One binary plays every role. Code is in `internal/`:

| Package | Does |
| --- | --- |
| `daemon` | Jobs, approval, limits, audit log, upload, upstream confirmation |
| `daemonapi` | The gRPC server, peer credentials, who may call what |
| `authz` | macOS Authorization Services |
| `window` | Standard-mode approval window (macOS, `osascript`) |
| `service` | Service files and the root setup script |
| `trust`, `openface`, `oms`, `modelid` | Signatures, trust list, policy, model IDs |
| `upstream` | The Hugging Face check |
| `netcheck` | Detecting blocked or intercepted hosts |
| `fetch` | BitTorrent and web seeds |
| `store`, `sandbox` | Format checks, promotion into the store, the confined parser |
| `catalog`, `inspect`, `mcpserver`, `installed` | Search, reports, MCP tools, reads |

## Data flow of an install

1. A client sends a signed OpenFace manifest and perhaps a `.torrent` (`RequestInstall`).
2. The daemon verifies the witness signature with its own keys, takes web seeds and trackers from the signed manifest, applies policy, and asks Hugging Face whether the files are at the commit.
3. The job waits. A person approves the job ID and model ID.
4. The daemon downloads into its private quarantine (or, for `migrate`, receives the files by `Upload`).
5. `store.Install` moves each signed file to a private staging folder, hashes all of it there, parses weight and config files in the sandbox, makes them read-only and renames the folder into place.

## Higher-security layout

| What | Where | Owner |
| --- | --- | --- |
| Binary | `/usr/local/libexec/llmnet/llmnet` | root |
| Trust list, policy, mode marker | `/etc/llmnet` | root |
| Store and daemon state | `/var/lib/llmnet` | `llmnet` |
| Socket | `/run/llmnet/daemon.sock` (Linux), `/var/lib/llmnet/run/daemon.sock` (macOS), mode 0666 | `llmnet` |
| macOS right | `org.llmnet.approve` | written by the root setup script, checked before each use |

On the system socket, any user may request, read jobs and installed models, and upload to a job of their own that was approved. Denying or cancelling is for the requester or root. Approving is for root, or a person who authenticates in the macOS dialog.

## Build and test

```bash
go build ./cmd/llmnet
go vet ./... && go test -race ./...
sh scripts/check-reproducible.sh
go test -run '^$' -fuzz '^FuzzGGUF$' -fuzztime 10m ./internal/store
```

Fuzz targets: `FuzzSafetensors`, `FuzzGGUF`, `FuzzTemplate` (`store`), `FuzzManifest` (`openface`), `FuzzBundle` (`oms`), `FuzzPolicy` (`trust`), `FuzzSnapshot` (`catalog`). CI runs each for 20 seconds, with vet, race tests on Linux and macOS, and `govulncheck`.

To try higher security, use a throwaway machine or container: `llmnet setup --system > setup.sh && sudo sh setup.sh`.

## Please test in particular

- The upstream check and its opt-out, `allow_unconfirmed_upstream`.
- The `Upload` call: paths, sizes, concurrency, cancel and restart.
- The Linux seccomp filter and the macOS `sandbox-exec` profile, both deny lists.
- The chat template check.
- The setup scripts, which a person runs as root.
- Hard links between installed models.

## Known limits

- One witness operator (OpenFace), and no llmnet witness or transparency log.
- Standard mode does not stop an agent with a shell, by design.
- No limit on connections to the system socket.
- The audit logs are local files with no tamper evidence: the daemon's, and the CLI's and MCP server's in the user's own store, which the user can edit. Commands run as root are only in the daemon's, if they reach it.
- Linux has no approval window or polkit prompt.
- The macOS dialog and window wording about the upstream check haven't been looked at on screen, and the window hasn't run from a launch agent.
- `migrate` has run on Linux only.
- No signed, updatable trust list yet.
- The release workflow has never run.
- `go-llsqlite/adapter`, which is linked into the binary, ships no license file.
