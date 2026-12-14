# Phase 0 spike

Status: done · December 2026. Gate A passed with a demo publisher key
(see the checklist). Next: [Phase 1 plan](spike-phase1.md).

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
| OMS verification | `internal/oms` | Key-based: ECDSA P-256/384/521 and Ed25519, standard library only. Keyless: sigstore-go, with an identity policy. Both check the statement and predicate types, then require the files on disk to match the signed list exactly |
| BitTorrent back end | `internal/fetch` | Downloads a magnet link into a quarantine directory with anacrolix/torrent. Tested against a local seeder |
| MCP server | `internal/mcpserver` | Stdio server with the read-only `model_id`, `verify_model`, `verify_openface_model`, `list_installed`, `get_model_path` and `check_network` tools. No install tool until the approval prompt exists |
| Network check | `internal/netcheck` | Detects block pages, TLS interception, DNS sinkholes and unreachable hosts, with advice for known filters (Xfinity). Runs before each fetch, as `llmnet netcheck`, and as the `check_network` MCP tool |
| OpenFace adapter | `internal/openface` | Verifies OpenFace witness signatures and maps the signed file list to a model ID at the mirror-attested tier |
| Store | `internal/store` | Install step: staging re-hash, format allowlist, safetensors/GGUF header checks, read-only store, receipts |
| CLI | `cmd/llmnet` | `modelid`, `verify`, `verify-openface`, `fetch`, `install`, `attest`, `list`, `path`, `netcheck`, `mcp`, `version` |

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
- [x] Keyless verification with sigstore-go 1.4.1 (`internal/oms/keyless.go`),
      2026-12-13. Checks the Fulcio certificate chain, an SCT, the Rekor
      entry, a trusted signing time and the signer identity (exact or a
      fully anchored regex, plus the OIDC issuer). The trusted root comes
      from Sigstore's public-good TUF repository, or a local
      `trusted_root.json` offline. Tested against an in-memory Sigstore
      and against a real keyless bundle from model-signing 1.1.0's test
      vectors, both offline (CI) and against the live TUF root.
- [x] Fetch a real OpenFace torrent. 2026-12-13, in the LXD sandbox:
      mlx-community/Qwen2.5-0.5B-Instruct-4bit (hybrid v1+v2, 290 MB,
      11 files) in 7 s from its `.torrent`. All 11 files matched OpenFace's
      per-file SHA-256 list. The magnet link alone stalled: its one seeder
      never sent the file list, so web seeds were never tried.
- [x] Map OpenFace's per-file SHA-256 list onto a model ID. The adapter
      drops `.gitattributes` (as OMS does), and the ID from the signed list
      matches the ID computed from the downloaded files.
- [x] Report which source served the bytes, 2026-12-13. `fetch` counts
      useful bytes per peer and per web seed from the torrent client's
      per-chunk callback (exact, including peers that disconnect) and
      returns them as `Sources`, with a percentage summary on stderr. On
      the Qwen3-4B run, OpenFace's own web seed served essentially all
      8.06 GB; the one swarm peer sent a few chunks and the Hugging Face
      web seed none.
- [x] OpenFace adapter (`internal/openface`): recomputes OpenFace's
      canonical digest, verifies v1 and v2 Ed25519 witness signatures
      against a trust list, and reports the model as mirror-attested.
      Checked end to end in the sandbox on the Qwen2.5-0.5B download; a
      one-byte change to any file fails it. OpenFace's live manifests carry
      only v1 signatures, so the witness name is unsigned: llmnet shows the
      name from the user's trust list instead.
- [x] End-to-end install (`internal/store`), 2026-12-13 in the sandbox:
      `.torrent` → quarantine → OpenFace witness check → re-hash in a
      private staging directory → format allowlist and safetensors header
      check → read-only `models/<model ID>` with a receipt. The model
      installed as mirror-attested; `path --verify` and the
      `get_model_path` MCP tool re-check it on use.
- [x] **Gate A demo** (`scripts/gate-a-demo.sh`), 2026-12-13 in the sandbox.
      No lab publishes OMS signatures for a model in OpenFace's catalog
      yet, so the script plays the publisher with a throwaway demo key:
      it signs the exact files of an OpenFace torrent with the official
      `model_signing` 1.1.1 tool and deletes the key. The client then
      downloads the files fresh from the OpenFace swarm, verifies the OMS
      bundle, and installs them as `publisher_signed`. A second store
      installs the same files as `mirror_attested` first; `llmnet attest`
      then upgrades it to `publisher_signed` with no new download. A real
      publisher signature is still an outreach task.
- [x] Throughput on a multi-GB model, 2026-12-13 in the sandbox
      (16 vCPU, ZFS): Qwen/Qwen3-4B from its OpenFace `.torrent`, 8.06 GB
      in 13 files, one swarm seeder plus OpenFace and Hugging Face web
      seeds.

      | Step | Time | Notes |
      |---|---|---|
      | Fetch to quarantine | 147 s | 55 MB/s (440 Mbit/s); 32 s user, 69 s sys CPU |
      | Install (witness check, hash, move, re-hash in staging, header checks) | 9.3 s | Two hashing passes over 8 GB |
      | `path --verify` (re-hash installed files) | 4.6 s | 1.75 GB/s, the same as `sha256sum` (4.6 s) |

      The download, not verification, sets the pace: checking costs about
      6% of the fetch time. Follow-ups:
      - **Memory, fixed:** the 3.9 GB peak was not Go memory (the heap
        peaked at 19 MB and anonymous RSS at 23 MB). It was file-backed
        pages: the storage memory-maps every downloaded file. Fetch now
        uses plain read/write I/O (`DisableMmap`); the rerun peaked at
        50 MB RSS and took 130 s. This also removes a crash: a mapped
        file that another process truncates kills the client with
        SIGBUS instead of returning an error.
      - **Sources, done:** see the item above. The swarm added almost
        nothing on this model, so web seeds carry today's swarms.
      - **Baseline:** compare with a direct download from the Hugging
        Face web seed to see how much the swarm adds.
- [x] Sidecar protocol: gRPC, decided 2026-12-13. Over a socket pair passed at launch (no socket file), control messages only (bytes go straight to quarantine), pinned and scanned dependencies. See *Plug-in boundary* in `design.md`.

## Try it

```bash
go build ./cmd/llmnet
./llmnet modelid path/to/model
./llmnet verify --bundle model.sig --key key.pub path/to/model
./llmnet verify --bundle model.sig --identity you@example.com --issuer https://accounts.google.com path/to/model   # keyless
./llmnet verify-openface --manifest manifest.json path/to/model
./llmnet install --openface-manifest manifest.json quarantine/<name>
./llmnet attest --bundle model.sig --key key.pub   # move an installed model up a tier
./llmnet list
./llmnet path --verify <model-id>
./llmnet fetch --quarantine ./quarantine 'magnet:?xt=urn:btih:...'
```

To use the MCP server from Claude Code:

```bash
claude mcp add llmnet -- /absolute/path/to/llmnet mcp
```

The tools that take a path read only the model store. To let them check files
elsewhere, add `--allow-dir /path/to/folder` after `mcp`. `check_network` checks
only the services llmnet depends on; `llmnet netcheck` can check any host.
