# Phase 0 spike

Status: in progress · December 2026

Phase 0 proves the riskiest assumptions before the MVP: that a Go core can
verify OpenSSF Model Signing (OMS) bundles, and that it can fetch the same
files from BitTorrent swarms, including OpenFace's, without trusting the
swarm.

**Gate A:** the Go core verifies an OMS-signed model and installs it from an
OpenFace swarm, end to end.

## What exists

| Piece | Package | State |
| --- | --- | --- |
| Model ID | `internal/modelid` | Done. Hashes a directory, rejects symlinks and path tricks |
| OMS verification (key-based) | `internal/oms` | Done for ECDSA P-256/384/521 and Ed25519 keys, standard library only. Checks the DSSE signature, statement and predicate types, then requires the files on disk to match the signed list exactly |
| BitTorrent back end | `internal/fetch` | Downloads a magnet link into a quarantine directory with anacrolix/torrent. Tested against a local seeder |
| MCP server | `internal/mcpserver` | Stdio server with the read-only `model_id`, `verify_model` and `check_network` tools |
| Network check | `internal/netcheck` | Detects block pages, TLS interception, DNS sinkholes and unreachable hosts, with advice for known filters (Xfinity). Runs before each fetch, as `llmnet netcheck`, and as the `check_network` MCP tool |
| CLI | `cmd/llmnet` | `modelid`, `verify`, `fetch`, `netcheck`, `mcp`, `version` |

## Model ID

A model ID is the SHA-256 of the canonical file list. Each file contributes
one line, `<sha256 hex>  <path>\n` (two spaces, as in `sha256sum`), and the
lines are sorted by path. Paths are relative, slash-separated, and may not
contain empty, `.` or `..` segments. The per-file digests are the ones OMS
lists in its `resources`, so the ID can be computed from a verified bundle
or from the files on disk.

## Still to do for Gate A

- [x] Check `internal/oms` against a bundle made by the `model_signing`
      reference tool (1.1.1, see `testdata/README.md`). The OMS subject
      digest is SHA-256 over the raw per-file digests, concatenated in path
      order; the Go code now checks it.
- [ ] Keyless verification with sigstore-go (Fulcio certificate, Rekor
      inclusion proof, identity policy).
- [x] Fetch a real OpenFace torrent. 2026-12-13, in the LXD sandbox:
      mlx-community/Qwen2.5-0.5B-Instruct-4bit (hybrid v1+v2, 290 MB,
      11 files) in 7 s from its `.torrent`. All 11 files matched OpenFace's
      per-file SHA-256 list. The magnet link alone stalled: its one seeder
      never sent the file list, so web seeds were never tried.
- [ ] Map OpenFace's per-file SHA-256 list onto a model ID. OpenFace counts
      `.gitattributes` as a model file and llmnet (like OMS) ignores it, so
      the adapter must drop it before computing the ID.
- [ ] Report which source served the bytes (peers or which web seed).
- [ ] OpenFace adapter: verify its Ed25519 witness signatures and report the
      model as mirror-attested.
- [ ] End-to-end demo: magnet → quarantine → OMS verify → read-only store.
- [ ] Throughput numbers on a multi-GB model.
- [ ] Decide the sidecar protocol (gRPC or framed stdio) for Phase 3.

## Try it

```bash
go build ./cmd/llmnet
./llmnet modelid path/to/model
./llmnet verify --bundle model.sig --key key.pub path/to/model
./llmnet fetch --quarantine ./quarantine 'magnet:?xt=urn:btih:...'
```

To use the MCP server from Claude Code:

```bash
claude mcp add llmnet -- /absolute/path/to/llmnet mcp
```
