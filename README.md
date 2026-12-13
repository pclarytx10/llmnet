# llmnet

> Working name. Status: Phase 0 spike done; Phase 1 (agent MVP) in planning.

An open-source peer-to-peer network for open-weight LLMs. It uses BitTorrent-style swarming and post-quantum encryption, and Tor-based anonymity is optional. A signed transparency log records who published each model. An MCP server lets coding agents search for, verify and, with a person's approval, install models.

## Why

Nearly all open-weight models are downloaded from a single hub. That makes the hub a single point of failure, a single place where models can be censored or taken down, and a single record of who downloaded what. Moving the bytes is largely solved: projects like [OpenFace](https://github.com/openface-ai/openface) already share weights over BitTorrent. The unsolved part is letting a coding agent install multi-gigabyte files from strangers *safely*. No existing MCP server downloads peer-to-peer or verifies who published a model. That gap is llmnet's focus.

## Goals

- **Agent-native (the core).** An MCP interface for search, inspection, fit checks, installs and verification. A human confirms every install.
- **Distributed hosting.** No single operator can take down or alter a model.
- **Verifiable integrity.** Every byte is checked against a content hash. Every model is tied to a signed publisher and its upstream source.
- **Modern encryption.** Every peer connection is authenticated and encrypted, with hybrid post-quantum key exchange.
- **Optional anonymity.** Download, and optionally seed, without revealing your IP address.

### Non-goals

Distributed inference or training, a token or incentive layer, hosting closed or license-violating weights, and judging model quality.

## Design at a glance

Full design: [docs/design.md](docs/design.md), covering the threat model, manifest format, MCP tool schemas, install pipeline, legal risks and roadmap.

| Layer | Choice |
| --- | --- |
| Transport | Pluggable and untrusted. BitTorrent v2 is built in and joins existing swarms, including OpenFace's. An optional Rust sidecar (iroh QUIC, BLAKE3) adds post-quantum encryption, chunk dedupe and Tor |
| Content | Only safetensors and GGUF files. Whole-file dedupe on BitTorrent, chunk-level dedupe on the native back end |
| Signing | [OpenSSF Model Signing](https://github.com/sigstore/model-transparency) bundles (Sigstore keyless or key-based), plus a signed in-toto attestation for license, provenance and transport hints |
| Crypto | TLS 1.3 with X25519 + ML-KEM-768 key exchange wherever llmnet controls the link. Integrity never depends on the link |
| Anonymity | Three modes: standard, private download, and full onion (seeders also hidden). Tor runs through Arti |
| Registry | Sigstore Rekor for keyless signatures, plus an append-only llmnet log with witnesses for everything else. No blockchain |
| Trust | Three tiers: publisher-signed, mirror-attested (a trusted witness checked the files against an upstream commit) and unverified. Signed trust lists and block lists that each user subscribes to set which signers count |
| Agents | Local-only MCP server that returns typed data and never raw model cards. Installs need a human's approval |
| Safety | Downloads go to quarantine, are hash- and signature-checked, run through sandboxed format parsers, and then become read-only |

```
Coding agent ──► MCP server ──► llmnet core (Go)
                                  │  resolver + policy ──► Rekor, llmnet logs, trust lists
                                  │  fetch broker ──► BitTorrent v2 (built in) ──► swarms, incl. OpenFace
                                  │               ├─► native sidecar (Rust, optional) ──► iroh peers, Tor
                                  │               └─► HTTPS web seeds
                                  │  install pipeline (quarantine, verify, sandbox)
                                  └► model store ──► llama.cpp / vLLM / Ollama
                     human approval ◄┘
```

## MCP tools (planned)

`search_models` · `inspect_model` · `check_fit` · `install_model` · `install_status` · `verify_model` · `list_installed` · `get_model_path` · `remove_model` · `check_network`

## Status

Phase 0 spike done (Gate A passed with a demo publisher key). The Go core computes model IDs; verifies OpenSSF Model Signing bundles, key-based and keyless (Sigstore); verifies OpenFace witness attestations; fetches from BitTorrent swarms and web seeds into quarantine; and installs into a read-only store after re-checking every file. Its MCP server offers read-only tools. See [docs/spike.md](docs/spike.md).

Phase 1, the agent MVP, is in planning: see [docs/spike-phase1.md](docs/spike-phase1.md).

```bash
go build ./cmd/llmnet && ./llmnet modelid path/to/model
```

## Roadmap

| Phase | Scope | Gate | What takes longest |
| --- | --- | --- | --- |
| **0 · Spike** (done) | Interoperate with OpenFace swarms, verify OMS signatures in Go, and build the skeleton of the core and MCP server | A signed model installs from an OpenFace swarm | Getting sigstore-go to verify real OMS bundles, and joining an OpenFace swarm |
| **1 · Agent MVP** (planning) | MCP server, install pipeline, BitTorrent v2 and web seeds, a static default trust list, and the mirror-attested tier | External security review | Sandboxing and approval prompts across platforms, testing against real multi-GB swarms, and waiting for the external reviewer |
| **2 · Trust** | llmnet log and witnesses, trust and block lists, Rekor checks, and publisher tools | Two independent log operators | Running logs, witnesses and gossip, and finding a second log operator |
| **3 · Native** | The Rust sidecar (iroh), chunk dedupe, Tor modes and an external audit | 1.0 release | Integrating iroh and Arti, the sidecar contract, and testing over Tor |

Coding agents speed up the parts that are mostly writing code: the MCP tools, CLI, signature checks, parsers, tests and fuzzing. They don't shorten the waiting: downloading real models over real swarms, cross-platform sandbox quirks, external security reviews, and coordinating with OpenFace and log operators.

**Help wanted.** llmnet is looking for contributors, especially people with experience in Go, BitTorrent, Sigstore and supply-chain security, sandboxing, or Rust networking (iroh, Arti). It also needs **external security reviewers** for the install pipeline, the parser sandbox and the MCP server before the MVP is announced, and independent operators for logs and witnesses in Phase 2. To get involved, open an issue or a discussion.

## Related projects

- **[OpenFace](https://github.com/openface-ai/openface)** shares model archives over BitTorrent v2 and web seeds. It overlaps most with llmnet, and we may build on it.
- **[llama.garden](https://www.reddit.com/r/LocalLLaMA/comments/1v2glcx/torrents_arrived/)** publishes torrents pinned to Hugging Face commits.
- **[sigstore/model-transparency](https://github.com/sigstore/model-transparency)** is OpenSSF's model-signing library. llmnet uses its signature format.
- **[iroh-blobs](https://docs.iroh.computer/protocols/blobs.md)** is the candidate transport, with BLAKE3 verified streaming.
- **[DeHug](https://pypi.org/project/dehug/)** pairs IPFS storage with a smart-contract registry.
- **[ollama-mcp](https://github.com/rawveg/ollama-mcp)** lets agents manage models through a central hub.

None of these combines P2P distribution with signed provenance and agent installs that require human approval. See [docs/design.md](docs/design.md#related-projects) for the full comparison.

## Security caveat

Hashes and signatures prove *who* published a model and that the bytes weren't changed. They do **not** prove that the weights are free of backdoors. Rely on publisher trust, provenance back to a source you trust, and outside evaluations.

## Stack (planned)

- **Go core:** anacrolix/torrent, sigstore-go, in-toto-golang and the official MCP Go SDK.
- **Rust sidecar (optional transport):** iroh, arti-client and blake3, connected to the core over gRPC on a socket pair the core passes in at launch (no socket file).

## License

[Apache-2.0](LICENSE)
