# Design doc: peer-to-peer network for open-weight LLMs

Status: draft · December 2026

## Summary

This is an open-source peer-to-peer network that distributes open-weight LLMs. It uses BitTorrent-style swarming and post-quantum encryption, and Tor-based anonymity is optional. Instead of a blockchain, a signed transparency log records who published what. An MCP server lets coding agents search for, verify and (with a person's approval) install models.

The central design bet: **agent-safe installs are the product.** Peer-to-peer distribution of model weights already exists (see [Related projects](#related-projects)), and model signing already has a standard (OpenSSF Model Signing). No existing MCP server downloads models peer-to-peer or checks who published them. llmnet's main contribution is the layer between a coding agent and a swarm of strangers: publisher verification, trust policy and human-approved installs.

## Goals

1. **Agent-native access.** A coding agent can search, inspect, verify and install models through MCP, with a human confirming installs. This is llmnet's main differentiator.
2. **Verifiable provenance.** Every model is signed in the [OpenSSF Model Signing](https://github.com/sigstore/model-transparency) (OMS) format and tied to a publisher identity and its upstream source. Every byte is checked against a content hash.
3. **Distributed hosting.** No single operator can take down or alter a model. Any peer can seed.
4. **Modern encryption.** Every peer connection is authenticated and encrypted, with post-quantum key exchange.
5. **Optional anonymity.** A user can download, and optionally seed, without revealing their IP address to peers or trackers.
6. **Reasonable throughput.** Downloads of 5–400 GB models finish in roughly the time a direct mirror would take, when anonymity is off.

## Non-goals

- **Distributed inference or training.** Petals and similar projects cover that. This network only moves weights.
- **A token, cryptocurrency or paid incentive layer.** See [Alternatives considered](#alternatives-considered).
- **Hosting closed or license-violating weights.** The network can't stop this, but clients and official trust lists won't surface them.
- **Judging model quality.** Benchmarks and evals belong in other tools. The network only carries signed metadata that points to them.

## Background and prior art

Today almost all open-weight models come from one place, the Hugging Face Hub. That makes it a single point of failure, a single place to censor or take down models, and a single log of who downloaded what. Several projects solve parts of the problem. None combines P2P distribution, signed provenance and agent access.

| Project | What it does | What we reuse or learn |
| --- | --- | --- |
| BitTorrent v2 (BEP 52) | Swarming with SHA-256 hash trees per file | Wire protocol, DHT, piece verification |
| iroh | QUIC transport with BLAKE3 verified streaming and hole punching | Candidate transport. Verifies partial downloads cheaply |
| IPFS / Kubo | Content-addressed P2P storage | Content addressing. Its DHT is slow for very large files |
| Academic Torrents | Torrent index for research datasets | Proof that researchers will seed large data |
| Hugging Face Xet | Chunk-level deduplicated storage | Content-defined chunking that dedupes fine-tunes |
| OpenSSF model_signing / Sigstore | Signatures and a transparency log for ML models | Manifest signing and the log design |
| Nostr | Signed events relayed by servers anyone can run | Publisher identity and announcements |
| Tor / Arti | Onion routing; Arti is the Rust implementation | Anonymous transport |
| Petals, Bittensor, Filecoin | Distributed inference, incentive networks, paid storage | Mostly lessons on what incentives cost |

What's new here is the combination of three things: chunk-level deduplication across model variants, a trust layer that records provenance, and an MCP interface safe enough to hand to an autonomous agent.

## Related projects

A December 2026 scan found several projects that share LLM weights over BitTorrent or IPFS. None also checks who published a model and offers a safe way for agents to install one. OpenFace overlaps most and is a candidate to work with rather than compete against.

### LLM weights over BitTorrent

| Project | What it does | Status (Dec 2026) | Gap llmnet fills |
| --- | --- | --- | --- |
| [OpenFace](https://github.com/openface-ai/openface) | Written in Go on anacrolix/torrent. Hybrid BitTorrent v1+v2 with web seeds, deterministic packing of Hugging Face commits, a drop-in `HF_ENDPOINT` proxy, cross-seeding of local caches, Ed25519-signed BEP-44 DHT pointers, and HTTPS and .onion mirrors | MIT. Created Dec 10, 2026; ~400 stars and v0.3.7 three days later | Signs catalog pointers with its own key, not per-publisher OMS signatures. No trust lists or MCP |
| [llama.garden](https://www.reddit.com/r/LocalLLaMA/comments/1v2glcx/torrents_arrived/) | Torrents plus web seeds, each tied to a specific Hugging Face commit | Announced July 2026 | No registry, signing or agent access |
| [LlamaTor](https://github.com/Nondzu/LlamaTor) | Shares models over BitTorrent | No commits since January 2025 | Inactive |
| [hf-torrent](https://pypi.org/project/hf-torrent) | Downloads Hugging Face models over BitTorrent using aria2c | No releases since 2024 | Inactive |
| [Weightless](https://github.com/iksnerd/weightless) | Go BitTorrent v1+v2 tracker, CLI and library | Early | Transport only |
| [ossllms](https://pypi.org/project/ossllms/) | SDK and CLI for a torrent-based model preservation network | Unclear | No provenance layer |

### Decentralized model hubs

| Project | Approach | Status |
| --- | --- | --- |
| [DeHug](https://pypi.org/project/dehug/) | IPFS/Filecoin storage with a smart-contract registry and a Transformers-like SDK | Hackathon stage |
| [SiaHub](https://forum.sia.tech/t/large-grant-siahub-a-hugging-face-compatible-model-hub-backed-by-sia/1099) | Hugging Face-compatible hub backed by the Sia network | Grant proposal |
| [OpenGradient model hub](https://www.theblock.co/amp/post/322677/opengradient-launches-decentralized-ai-model-hub-challenging-traditional-platforms) | P2P storage of weights and metadata | Launched; adoption unclear |
| [from-ipfs](https://pypi.org/project/from-ipfs/), [transformers-ipfs](https://pypi.org/project/transformers-ipfs/) | Load models through `ipfs://` URIs | Small libraries |

### Building blocks to reuse

- **[sigstore/model-transparency](https://github.com/sigstore/model-transparency)** is the OpenSSF model-signing library. It reached v1.0 in April 2025, records signatures in the Rekor transparency log, and is actively maintained. Base the manifest signature format on it rather than inventing one.
- **[iroh-blobs](https://docs.iroh.computer/protocols/blobs.md)** provides BLAKE3 verified streaming, range downloads and resumption. iroh promotes it for [distributed AI](https://iroh.computer/solutions/distributed-ai), and Nous Research's Psyche uses it.
- **[Dragonfly](https://github.com/dragonflyoss/dragonfly)** is a CNCF project that speeds up model downloads with P2P inside a cluster. It is a useful design reference, but it isn't a public network.

### MCP servers for local models

[ollama-mcp](https://github.com/rawveg/ollama-mcp), [LM Studio MCP Bridge](https://glama.ai/mcp/servers/ozwei/lmstudio-mcp-bridge) and [Local AI MCP](https://glama.ai/mcp/servers/pvmnw7aink) let agents search for, pull and manage models. All of them wrap central hubs. None downloads over P2P, verifies signatures or requires a person to approve installs.

### Out of scope but adjacent

[SwarmLLM](https://github.com/enapt/SwarmLLM) and [Petals](https://github.com/bigscience-workshop/petals) split inference across many machines. That is a non-goal here.

### What this changes in the plan

1. Contact OpenFace before Phase 0. Its swarm roughly matches the Phase 1 goals, so llmnet could add the trust and agent layers on top of it.
2. **Adopted:** OpenSSF Model Signing is the signature format (see [Model manifest format](#model-manifest-format)).
3. **Adopted:** the agent layer (MCP server, trust policy, install pipeline) is the product's center (see [Summary](#summary)).

Status and star counts were checked on GitHub on 2026-12-13. The other details come from project pages and news posts, and none of the software has been tested.

## Threat model

The most likely serious attack is a malicious or backdoored model that an agent installs on a developer's machine. Network surveillance is real, but it ranks second.

### Adversaries

| Adversary | Capability | Goal |
| --- | --- | --- |
| Malicious publisher | Publishes models under a new or stolen key | Code execution, backdoored weights, prompt injection into agents |
| Malicious peer | Serves bad pieces, lies in the DHT, makes many fake identities (sybils) | Corrupt downloads, eclipse a victim, map who downloads what |
| Passive network observer (ISP, state) | Sees traffic metadata | Learn who downloads or seeds which models |
| Active network attacker | Intercepts, blocks or alters traffic | Block access, swap content, break encryption later (record now, decrypt later) |
| Compromised registry or trust-list operator | Signs bad entries or hides history | Push a malicious update to many users |
| Rights holder or regulator | Legal pressure on visible seeders | Takedowns, identifying seeders |

### What we protect

- **Integrity.** Users get exactly the bytes the publisher signed. Defended by content hashes, signatures and the transparency log.
- **Authenticity and provenance.** Who published this, and which upstream commit it came from. Defended by publisher keys and provenance fields in the manifest.
- **Host safety.** Installing a model never runs code. Defended by the install pipeline and file-format allowlist.
- **Confidentiality of traffic.** Defended by encryption on every peer link.
- **Downloader anonymity.** Available only in anonymous mode, and only against observers and peers. It does not hold against a global passive adversary.
- **Availability.** Defended by swarming, multiple seeders and HTTP web seeds.

### Explicit limits

- **Backdoored weights cannot be detected by hashing.** A signature proves who published a model, not that the model is safe. Trust lists and provenance are the defence.
- **Seeders in clearnet mode are visible.** Users must opt in to seeding, and the client must say this clearly.
- **Tor does not defeat traffic correlation** by an adversary who watches both ends.

## Architecture overview

The system is one local daemon with four parts, an MCP front end and a human approval step. The agent never touches the network directly. Every byte passes through the resolver, the transport's hash checks and the install pipeline before inference tools can read it.

```mermaid
flowchart TB
    agent["Coding agent<br/>(Claude Code, others)"] --> mcp["MCP server<br/>local, stdio only<br/>typed data, no cards"]
    mcp -- tool calls --> resolver

    subgraph daemon["Local daemon (unprivileged)"]
        direction LR
        resolver["Resolver + policy<br/>name to manifest<br/>log and trust checks"] --> transport["Transport<br/>QUIC, PQ-hybrid TLS<br/>optional Arti (Tor)"]
        transport --> pipeline["Install pipeline<br/>quarantine, verify<br/>sandboxed parsers"]
        pipeline --> store["Chunk store<br/>BLAKE3 chunks<br/>read-only model files"]
    end

    pipeline -- "install?" --> approval["Human approval<br/>OS prompt, outside<br/>the agent's reach"]
    store -- reads files --> inference["Inference tools<br/>llama.cpp, vLLM, Ollama"]
    resolver --> logs["Transparency logs,<br/>witnesses, trust lists"]
    transport --> peers["Peers, DHT,<br/>HTTPS web seeds"]

    style pipeline stroke-width:3px
```

The install pipeline is highlighted because it is where untrusted bytes become files on disk. It is the most security-critical part of the system.

## Transport and content addressing

The network is content-addressed by BLAKE3 hash and carried over QUIC. It reuses iroh's verified-streaming transport, and BitTorrent v2 provides compatibility.

### Content addressing

- **Chunks.** Each weight file is split into chunks of about 4 MiB by content-defined chunking (FastCDC). Chunks are addressed by their BLAKE3 hash.
- **Deduplication.** A fine-tune that changes only some tensors shares every unchanged chunk with its base model. Re-uploads and quantization variants that share tensors also dedupe.
- **Verified streaming.** A BLAKE3 tree (Bao encoding) lets a client verify every 16 KiB of a chunk as it arrives. A bad peer is caught on the first bad piece.
- **Model identity.** A model is identified by the digest of its OMS signature bundle, which lists every file's SHA-256. BLAKE3 chunk roots are transport hints in the metadata attestation.

### Peer discovery

1. **Mainline DHT** (Kademlia, as in BitTorrent) maps a model root to peers that hold it. It uses BEP 44/46 mutable items for publisher announcements.
2. **Optional trackers** speed up discovery for popular models. They're interchangeable and hold no authority.
3. **Web seeds.** A manifest may list HTTPS mirrors, including the upstream Hugging Face URL, so a new model is downloadable before anyone seeds it.
4. **Local peer discovery** on the LAN (mDNS), so a lab or office downloads each model from the internet once.

### Wire protocol

- QUIC (RFC 9000) with hole punching. A relay fallback works through NAT. Relays only forward encrypted bytes.
- Rarest-first piece selection across peers. Endgame mode for the last chunks.
- **BitTorrent v2 bridge.** The client also exports each model as a BEP 52 torrent, so libtorrent clients like qBittorrent can seed it. Hashes differ (SHA-256 vs BLAKE3), so the manifest records both.

### Storage

- A local chunk store, deduplicated across all models on the machine.
- The model is assembled into normal files (safetensors, GGUF) by reflink or hard link where the filesystem allows, so inference tools read ordinary files.
- Seeding is opt-in, capped by disk and bandwidth limits the user sets.

## Cryptography

Every primitive is a current standard. Key exchange is post-quantum hybrid from day one. Publisher signatures use the OpenSSF Model Signing standard so that existing tools can verify them. That standard has no post-quantum algorithm yet, and we accept the gap for now in exchange for interoperability. Signatures and key exchange are versioned, so algorithms can be swapped later.

| Purpose | Algorithm | Notes |
| --- | --- | --- |
| Peer link encryption | TLS 1.3 inside QUIC | Peers authenticate with raw public keys, not certificates |
| Key exchange | X25519 + ML-KEM-768 hybrid (FIPS 203) | Protects against recording traffic now and decrypting it later |
| Peer identity | Ed25519 | Short-lived, and rotated in anonymous mode so sessions can't be linked |
| Publisher signatures | OpenSSF Model Signing (Sigstore bundle with a DSSE envelope and an in-toto statement) | Sigstore keyless certificates, a private key, a certificate, or a PKCS#11 hardware key. Post-quantum signatures are added when OMS supports them (see Open questions) |
| Content hashing | SHA-256 per file (the OMS default), BLAKE3 for transport chunks | |
| Transparency log | Sigstore Rekor for keyless signatures, plus an llmnet log (RFC 9162-style Merkle log) for key-signed models, trust lists and yanks | Log checkpoints are signed by the log and countersigned by witnesses |
| Local key storage | OS keychain, Secure Enclave or TPM where available | Publisher keys can live on a hardware key (FIDO2 or YubiKey via PKCS#11) |

### Rules

- Don't invent any cryptography or signature formats. Use audited libraries: rustls, the RustCrypto ML-KEM crate (or aws-lc-rs), blake3, and a Sigstore client (sigstore-rs, or the `model_signing` reference implementation for test vectors).
- Every signed object carries an algorithm identifier and a version. Clients refuse unknown or deprecated algorithms.
- Publisher key rotation and revocation are entries in the transparency log, signed by the old key or by a pre-committed recovery key.

## Anonymity

Anonymity is a mode the user picks, with an honest cost. Encrypting each link hides content but not who talks to whom, so hiding metadata needs onion routing. Onion routing is slow, and moving hundreds of gigabytes over it strains a volunteer network.

| Mode | Downloader IP visible to | Seeder IP visible to | Expected speed | Use when |
| --- | --- | --- | --- | --- |
| Standard | Peers, trackers | Peers, trackers | Line rate | Nothing sensitive about what you download |
| Private download | Nobody in the network | Peers (seeders stay on clearnet) | 2–20 MB/s | You want to hide what you fetch |
| Full onion | Nobody in the network | Nobody in the network | 0.5–5 MB/s | High-risk users and seeders |

Speeds are rough estimates to check in testing.

### How private download works

- The client embeds **Arti** (Tor in Rust). DHT lookups, tracker queries and manifest fetches all go over Tor.
- Chunks are fetched from many seeders at once, each over its own Tor circuit. Fetching in parallel makes up for the speed of each circuit.
- Seeders don't learn who is downloading. They only see Tor exit or rendezvous traffic.
- **Optional:** support Tor Conflux (multipath circuits), and an I2P transport as an alternative.

### Full onion mode

- Seeders publish an onion service address in the DHT instead of an IP address.
- Downloader and seeder meet at a rendezvous point, and neither learns the other's IP.
- **Bandwidth etiquette.** Throttle full-onion seeding by default, and encourage onion seeders to also run a Tor relay.

### Fingerprinting and leaks to avoid

- No telemetry, crash reports or update checks except over the same transport as the mode.
- Rotate peer IDs per session in anonymous modes. Never reuse a clearnet peer ID over Tor.
- Fetch chunks in random order across peers, so the download pattern doesn't identify the model.
- **The MCP server is local only** (stdio or a Unix socket). It must not expose an agent's searches over the network.

## Registry, publisher identity and trust lists

Names and trust live in three separate layers. A transparency log records what was published. Publisher keys say who published it. Trust lists, which each user picks, decide what that user's client will install.

### Publisher identity

- A publisher is whatever OMS can verify: a Sigstore keyless identity, a public key, or a certificate chain.
- **Keyless identities (preferred for labs).** Signing through Sigstore ties a model to an OIDC identity, such as a GitHub Actions workflow in the publisher's org or a verified email address. The signature is recorded in Rekor. This gives identity binding without llmnet building its own.
- **Key-based publishers.** An Ed25519 or ECDSA key, optionally on a hardware key through PKCS#11. Its ID is the hash of the public key, shown as `pub1…` in base32. A key-based publisher can add a signed proof of a domain (DNS TXT or `/.well-known/`) to the llmnet log.
- **Anonymous publishers are allowed.** They sign with a bare key and no identity binding, and the default trust lists don't include them.

### Transparency log

- Keyless OMS signatures are already recorded in **Sigstore's Rekor** log. llmnet verifies their inclusion proofs and doesn't duplicate them.
- An **llmnet log** (append-only Merkle log, RFC 9162 style) records what Rekor doesn't cover: key-signed models, metadata attestations, domain bindings, key rotations, revocations, trust lists and yanks (a publisher withdrawing a version).
- **Several independent logs** can run. A model must appear in Rekor or in at least one llmnet log the client trusts before it installs.
- **Witnesses** (independent servers) cosign log checkpoints, so a log can't show different histories to different users.
- **Gossip.** Clients exchange the latest checkpoints over the DHT and Nostr, and flag any log that contradicts itself.
- A log can't block a publisher it doesn't like: publishers can use any log, and clients can trust several.

### Human-readable names

- Names look like `<publisher-handle>/<model>@<version>`, for example `qwen/Qwen3-32B@2026-06-01`.
- A name resolves to a model ID through a signed record from that publisher (BEP 46 mutable DHT item) that is also logged. The log entry is what makes it trusted.
- Handles aren't globally unique. A trust list maps handles to publisher keys, much like a package repository's signing keys.

### Trust lists

- A trust list is a signed document listing publisher keys, with optional notes such as "official upstream" or "community quantizer". It can also list specific manifests to block.
- Users subscribe to one or more lists. The client ships with a default list kept by project maintainers. It covers upstream labs with verified bindings and a few well-known quantizers.
- Install policies: `trusted-only` (the default for agents), `warn` and `any`.
- Lists are themselves logged, so changes to them are public.

## Model manifest format

A model version is described by two signed documents, both in standard in-toto and Sigstore formats. llmnet doesn't define its own signature format.

1. **OMS signature bundle (`model.sig`).** This is produced by OpenSSF Model Signing, unchanged. Its in-toto statement lists every file and its SHA-256 digest. Anyone can verify it with the stock `model_signing verify` tool, without llmnet.
2. **llmnet metadata attestation (`llmnet.intoto.json`).** This is a DSSE-signed in-toto statement that carries what OMS doesn't: license, provenance, model facts and web seeds. Its subject is the digest of the OMS bundle, so the two can't be separated. It is signed by the same identity.

The model's identity is the digest of the OMS bundle. A client trusts nothing about a model that isn't in one of these two documents.

### OMS signature bundle (abridged)

The OMS format is a Sigstore bundle containing a DSSE envelope with an in-toto statement. Field names below follow the [model_signing format](https://github.com/sigstore/model-transparency/blob/main/docs/model_signing_format.md). Check the spec for the exact current schema.

```json
{
  "_type": "https://in-toto.io/Statement/v1",
  "subject": [{ "name": "Qwen3-32B-Instruct", "digest": { "sha256": "…" } }],
  "predicateType": "https://model_signing/signature/v1.0",
  "predicate": {
    "serialization": { "method": "files", "hash_type": "sha256", "allow_symlinks": false },
    "resources": [
      { "name": "model-00001-of-00017.safetensors", "algorithm": "sha256", "digest": "…" },
      { "name": "config.json", "algorithm": "sha256", "digest": "…" }
    ]
  }
}
```

### llmnet metadata attestation

```json
{
  "_type": "https://in-toto.io/Statement/v1",
  "subject": [{ "name": "model.sig", "digest": { "sha256": "<digest of the OMS bundle>" } }],
  "predicateType": "https://github.com/pclarytx10/llmnet/attestation/metadata/v1",
  "predicate": {
    "name": "qwen/Qwen3-32B-Instruct",
    "version": "2026-06-01",
    "license": { "spdx": "Apache-2.0", "url": "https://…/LICENSE" },
    "provenance": {
      "upstream": "hf://Qwen/Qwen3-32B-Instruct",
      "upstream_commit": "a1b2c3…",
      "derived_from": null,
      "transform": null
    },
    "model": {
      "architecture": "qwen3",
      "parameters": 32800000000,
      "context_length": 131072,
      "format": "safetensors",
      "dtype": "bf16",
      "tasks": ["chat", "code", "tool-use"]
    },
    "transport": {
      "btv2_infohash": "…",
      "blake3_roots": { "model-00001-of-00017.safetensors": "…" },
      "web_seeds": ["https://huggingface.co/Qwen/Qwen3-32B-Instruct/resolve/a1b2c3/"]
    },
    "card": { "sha256": "…", "path": "README.md" },
    "evals": [{ "name": "…", "url": "…" }]
  }
}
```

The `transport` block is a set of hints only. Integrity always comes from the OMS file digests, whatever transport delivered the bytes.

### Validation rules

- Both documents must verify against the same signer identity. That identity must meet the user's trust policy and appear in Rekor or a trusted llmnet log.
- Every file in the OMS `resources` list must match on disk after download. A file present on disk but missing from the list fails the install.
- `format` must be `safetensors` or `gguf`. Models containing `.bin`, `.pt`, `.pkl`, `.py` or any other executable files are rejected.
- Only these other files are allowed: `config.json`, `tokenizer.json`, `tokenizer_config.json`, `generation_config.json`, chat templates, `LICENSE` and `README.md`. Each has a size limit.
- **Derived models** (quantizations, fine-tunes, merges) must set `derived_from` to the parent's OMS bundle digest. They must also set `transform`, for example `{"tool": "llama.cpp quantize", "version": "b6123", "params": "Q4_K_M"}`, so anyone can rebuild the model and check the result.
- Chat templates (Jinja) are treated as untrusted. Inference tools must render them in a sandbox, which is a known risk in llama.cpp and transformers.
- If OMS later adds model-card predicates to its own statement, llmnet will move matching fields there and keep the attestation for the rest.

## MCP server interface for coding agents

This is the part of llmnet nothing else provides. Existing MCP servers for local models (ollama-mcp, LM Studio MCP Bridge, Local AI MCP) wrap central hubs. None of them downloads peer-to-peer, checks who published a model, or requires a person to approve installs. The MCP server and the install pipeline behind it get the most design and review effort.

The MCP server runs locally next to the daemon. It gives agents structured, typed data and never free text that an agent might follow as instructions. Installing a model needs a human's confirmation unless the user has set a policy that allows it.

### Tools

A *model ID* is the SHA-256 digest of a model's OMS signature bundle.

| Tool | Inputs | Returns | Side effects |
| --- | --- | --- | --- |
| `search_models` | query, filters: architecture, max parameters, max size GB, format, quantization, license, task, `trusted_only` (default true) | List of model summaries: name, version, publisher, trust status, size, format, license, model ID | None |
| `inspect_model` | name or model ID | Full manifest fields, trust path, log inclusion status, provenance chain, peer and seeder count, estimated download time | None |
| `check_fit` | model ID, optional target device | Whether it fits in local VRAM and RAM at its quantization, and the disk space needed | None (reads hardware info) |
| `install_model` | model ID, destination (default: managed store), `dry_run` | A job ID, plus the confirmation prompt shown to the user | Downloads after the user confirms |
| `install_status` | job ID | Progress, speed, peers, verification state | None |
| `verify_model` | path or model ID | Hash, signature and log checks, each pass or fail | None |
| `list_installed` | none | Installed models with paths and model IDs | None |
| `get_model_path` | model ID | Local path plus suggested settings for llama.cpp, vLLM or Ollama | None |
| `remove_model` | model ID | Confirmation | Deletes after the user confirms |

### Agent-safety rules

1. **No free text from publishers goes into tool results.** Model cards are summarized into fixed fields such as license, intended use and languages, and stay readable only through the human UI. A `card_url` field lets a person open it.
2. **Fields that might contain text are fenced.** Names and descriptions are length-limited, stripped of control characters, and marked as `untrusted_text` in the schema.
3. **Every install is confirmed by a person**, outside the agent. The confirmation shows the name, publisher, trust path, size and license, through the OS notification system or the client UI. It is never a tool result the agent can answer.
4. **Policy file.** `~/.config/llmnet/policy.toml` can allow automatic installs only from specific trust lists, below a size limit and under specific licenses. Agents can't edit it through MCP.
5. **Never runs code.** No tool runs a script, sets up a Python environment, or follows `trust_remote_code`.
6. **Rate limits and audit log.** Every MCP call is logged locally with the requesting client's name.

### Example agent flow

1. The agent calls `search_models` with "coding model, ≤16 GB VRAM, Apache-2.0".
2. It calls `check_fit` on the top three results and picks the one that fits.
3. It calls `install_model`. The user sees a prompt and approves it.
4. The agent polls `install_status`, then calls `get_model_path` and writes the inference config.

## Install pipeline and client-side security

An install moves through fixed stages, and any failure stops it with nothing written outside quarantine. A model becomes visible to inference tools only after every check passes.

1. **Resolve.** Name to model ID, through a trusted log entry.
2. **Policy check.** Trust list, license, size and format against the user's policy. Untrusted means stop, or ask in `warn` mode.
3. **Human confirmation**, unless the policy allows an automatic install.
4. **Fetch into quarantine.** Chunks go to a quarantine directory. Each 16 KiB is verified as it arrives, and bad peers are banned.
5. **Assemble and verify.** Every file's SHA-256 must match the OMS bundle, and no extra files may be present. The OMS signature and the metadata attestation are checked again.
6. **Static checks**, run in a sandboxed parser process:
    - safetensors: the header is valid JSON under 100 MB, and tensor offsets are in bounds and don't overlap.
    - GGUF: the version is supported, metadata counts and string lengths are bounded, and tensor offsets are in bounds. These checks target known GGUF parser bugs.
    - Config and tokenizer JSON follow the schema. Chat templates are parsed, but never rendered here.
    - No file outside the allowlist.
7. **Promote.** Move or link the files into the model store as read-only, and record them in the local install log.

### Hardening

- The parser and verifier run as a separate process without network access, sandboxed with seccomp on Linux, sandbox-exec on macOS and AppContainer on Windows.
- The daemon runs as an unprivileged user. Seeding serves only verified chunks.
- **Reproducible builds and signed releases** for the client itself. Releases are logged in the same transparency log, so the client's own supply chain is checkable.
- `cargo-vet` or `cargo-audit` in CI, and a minimal dependency policy.

### What this does not catch

Backdoored weights, poisoned fine-tunes and harmful behaviour pass every check above. The only defences are publisher trust, a provenance chain back to a lab you trust, and external evals. The client must say so plainly in the UI.

## Licensing, moderation and legal

The protocol is neutral, but the project isn't. Moderation happens in the trust lists and clients, not in the network. Get a lawyer's review before launch, especially on seeder liability and export controls.

### Licensing

- Every manifest has a license. Clients show license terms that carry conditions (for example the Llama Community License or Gemma terms) before installing, and the policy file can filter by license.
- The default trust list includes only models whose licenses allow redistribution. Mirroring a model also has to follow its license's attribution and notice rules.
- The project's own code is licensed under [Apache-2.0](../LICENSE), which includes a patent grant.

### Moderation

- **Block lists** are signed and logged, and users subscribe to them like trust lists. The default client subscribes to the project's list. It covers models proven to carry malware, manifests with stolen keys, and illegal content.
- **Yanks.** A publisher can withdraw a version. Clients warn about withdrawn models that are already installed.
- **Seeding.** Clients only seed models that are on the user's trust lists and not blocked, unless the user changes this. Most seeders then avoid carrying content they never chose.
- **Abuse reports** go to the maintainers of a list, not to the network.

### Legal risks to review

| Risk | Who is exposed | Mitigation |
| --- | --- | --- |
| Seeding a model whose license forbids redistribution | Clearnet seeders | License filter, trust-list defaults, opt-in seeding |
| Copyright claims over weights or training data | Seeders, list maintainers | Takedowns through block lists; legal review |
| Export controls on frontier models (US AI diffusion rules, as amended) | Maintainers, seeders in some countries | Review which open models are covered. They are likely exempt but need checking |
| EU AI Act duties for general-purpose AI models | Distributors in the EU | Pass model documentation through the manifest. Review distributor duties |
| Tools that are seen as built for evading the law | Project | Clear purpose, active moderation, no anonymous publishing on default lists |

## Alternatives considered

A blockchain was the main alternative for the registry. It was rejected because a transparency log with witnesses gives the same tamper evidence with no token, fees or consensus layer.

| Option | What it would give | Why not (or not yet) |
| --- | --- | --- |
| Blockchain registry (Ethereum L2 or a custom chain) | Global ordering, censorship-resistant names | Gas fees to publish; on-chain data is public forever and links identities; adds a token or a dependency on one chain; a log with witnesses already prevents equivocation |
| Token incentives for seeding (Filecoin-style) | Pays seeders, so popular models stay available | Draws speculation and fake seeders; possible securities law exposure; proving storage is complex. Revisit only if availability fails without it |
| IPFS as the transport | Existing network and tooling | DHT is slow for content split into millions of chunks; weak bulk throughput. Instead, keep it compatible through CIDs (IPFS content IDs) in the manifest |
| BitTorrent v2 only | Mature clients, huge seeder base | No verified streaming or cross-model dedupe. Kept as a compatibility bridge |
| A central signed index (like a Linux package repository) | Simple and fast | Single point of control and takedown. A log with several operators keeps the simplicity and removes the single point |
| Nostr as the only registry | Simple signed events relayed by anyone | No guarantee of a single history. Kept for announcements and gossip |

**When a blockchain would make sense:** if the project later needs global, censorship-resistant name ownership (for example, first come first served handles), then anchoring periodic log checkpoints to a public chain is a cheap add-on. It doesn't need a project token.

## Roadmap and MVP milestones

The MVP is Phase 1 plus the MCP server from Phase 2. That version is a clearnet swarm of signed models that an agent can install safely. Anonymity comes after trust, because an anonymous network with no trust layer is a malware channel.

```mermaid
flowchart LR
    p0["<b>Phase 0 · Spike</b><br/>Transport bake-off<br/>Dedupe measurements<br/>Manifest v0 draft"]
    gA{{"Gate A:<br/>transport chosen"}}
    p1["<b>Phase 1 · Swarm</b><br/>Daemon and CLI<br/>Signed manifests<br/>Verified chunk swarm<br/>Web seeds, BT bridge"]
    gB{{"Gate B:<br/>dedupe and speed<br/>targets met"}}
    p2["<b>Phase 2 · Trust</b><br/>Transparency log<br/>Trust lists<br/>MCP server<br/>Install pipeline"]
    gC{{"Gate C:<br/>security review"}}
    p3["<b>Phase 3 · Anonymity</b><br/>Arti (Tor) transport<br/>Private download<br/>Opt-in onion seeding<br/>External audit"]
    rel(["1.0 release"])

    p0 --> gA --> p1 --> gB --> p2 --> gC --> p3 --> rel
```

Each gate is a go or no-go review. **Gate A:** pick iroh or libtorrent from spike throughput numbers. **Gate B:** dedupe saves real space on fine-tune families, and swarm downloads keep pace with a direct mirror. **Gate C:** an outside security review of the install pipeline, parser sandbox and MCP server, done before anonymity ships.

**Suggested stack:** Rust (tokio, iroh or libtorrent-rs bindings, rustls, arti-client, blake3, RustCrypto ML-KEM, sigstore-rs) and the `rmcp` crate for the MCP server. The UI is a CLI first, with a Tauri desktop app later.

## Open questions

- [ ] **Project name.** `llmnet` in this doc is a placeholder.
- [ ] **iroh or libtorrent as the main transport?** iroh offers verified streaming and Rust-native QUIC. libtorrent offers maturity and an existing seeder base. A two-week spike should settle this with throughput numbers.
- [ ] **Chunk size and chunking method.** FastCDC at 4 MiB versus fixed chunks aligned to tensor boundaries. Measure the dedupe ratio on real fine-tune and quantization families (Llama, Qwen, Mistral).
- [ ] **Who runs the first logs and witnesses?** We need at least two independent operators at launch.
- [ ] **Who maintains the default trust list?** We need a governance model before 1.0.
- [ ] **Is Tor bandwidth acceptable?** Ask the Tor Project before shipping full onion seeding by default.
- [ ] **Hugging Face relationship.** Ask whether it would cooperate (mirroring, identity binding through its API) or whether we should only reference it as a web seed.
- [ ] **Legal review** of seeder liability, export controls and EU AI Act distributor duties.
- [ ] **Post-quantum publisher signatures.** OMS and Sigstore don't offer ML-DSA yet. Track Sigstore's post-quantum work, and decide whether to add an optional ML-DSA co-signature in the metadata attestation before then.
- [ ] **Reliance on public Sigstore.** Keyless signing depends on Fulcio and Rekor, which the Linux Foundation runs. Decide whether llmnet logs should mirror or witness Rekor checkpoints.
- [ ] **Signals for backdoored or poisoned models.** Is there anything practical beyond provenance? Track research on weight scanning and behavioural evals.
