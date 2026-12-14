# Design doc: peer-to-peer network for open-weight LLMs

Status: draft · December 2026

## Summary

This is an open-source peer-to-peer network that distributes open-weight LLMs. It uses BitTorrent swarms and HTTPS web seeds. Instead of a blockchain, signed transparency logs record who published what: Sigstore's Rekor today, and llmnet's own log from Phase 2. The MVP's mirror-attested models are in neither. An MCP server lets coding agents search for, verify and (with a person's approval) install models. A native transport, chunk dedupe, Tor anonymity and Nostr gossip come later, and are described in the [appendix](#appendix-later-work).

The central design bet: **agent-safe installs are the product.** Peer-to-peer distribution of model weights already exists (see [Related projects](#related-projects)), and model signing already has a standard (OpenSSF Model Signing). No existing MCP server downloads models peer-to-peer or checks who published them. llmnet's main contribution is the layer between a coding agent and a swarm of strangers: publisher verification, trust policy and human-approved installs.

## Goals

1. **Agent-native access.** A coding agent can search, inspect, verify and install models through MCP, with a human confirming installs. This is llmnet's main differentiator.
2. **Verifiable provenance.** Every model is signed in the [OpenSSF Model Signing](https://github.com/sigstore/model-transparency) (OMS) format and tied to a publisher identity and its upstream source. Every byte is checked against a content hash.
3. **Distributed hosting.** No single operator can take down or alter a model. Any peer can seed.
4. **Modern encryption.** Connections that llmnet controls (logs, catalogs and web seeds) use TLS 1.3 with post-quantum hybrid key exchange. Integrity never depends on link encryption.
5. **Reasonable throughput.** Downloads of 5–400 GB models finish in roughly the time a direct mirror would take.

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
| iroh | QUIC transport with BLAKE3 verified streaming and hole punching | Basis of the optional native back end (Rust sidecar) |
| IPFS / Kubo | Content-addressed P2P storage | Content addressing. Its DHT is slow for very large files |
| Academic Torrents | Torrent index for research datasets | Proof that researchers will seed large data |
| Hugging Face Xet | Chunk-level deduplicated storage | Content-defined chunking that dedupes fine-tunes |
| OpenSSF model_signing / Sigstore | Signatures and a transparency log for ML models | Manifest signing and the log design |
| Nostr | Signed events relayed by servers anyone can run | Publisher identity and announcements |
| Tor / Arti | Onion routing; Arti is the Rust implementation | Anonymous transport |
| Petals, Bittensor, Filecoin | Distributed inference, incentive networks, paid storage | Mostly lessons on what incentives cost |

What's new here is the combination of two things: a trust layer that records provenance, and an MCP interface safe enough to hand to an autonomous agent.

## Related projects

A December 2026 scan found several projects that share LLM weights over BitTorrent or IPFS. None also checks who published a model and offers a safe way for agents to install one. OpenFace overlaps most and is a candidate to work with rather than compete against.

### LLM weights over BitTorrent

| Project | What it does | Status (Dec 2026) | Gap llmnet fills |
| --- | --- | --- | --- |
| [OpenFace](https://github.com/openface-ai/openface) | Written in Go on anacrolix/torrent. Hybrid BitTorrent v1+v2 with web seeds, deterministic packing of Hugging Face commits, a drop-in `HF_ENDPOINT` proxy, cross-seeding of local caches, Ed25519-signed BEP-44 DHT pointers, and HTTPS and .onion mirrors | MIT. Created Dec 10, 2026; ~400 stars and v0.3.7 three days later | Manifests and DHT pointers are signed by two OpenFace-run witness keys, not by each model's publisher. No transparency log, trust lists or MCP |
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

1. **Adopted:** join OpenFace's swarms through the BitTorrent v2 back end, without forking it or trusting its catalog. Ask its maintainers about adding a field for publisher signatures to their manifests.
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

- **Integrity.** Users get exactly the bytes a publisher signed or a witness attested. Defended by content hashes and signatures, and by transparency logs where the signature is in one.
- **Authenticity and provenance.** Who published this, and which upstream commit it came from. Defended by publisher keys and provenance fields in the manifest.
- **Host safety.** Installing a model never runs code. Defended by the install pipeline and file-format allowlist.
- **Confidentiality of traffic.** HTTPS traffic is encrypted. BitTorrent traffic is only obfuscated, and the client says so plainly.
- **Availability.** Defended by swarming, multiple seeders and HTTP web seeds.

### Explicit limits

- **Backdoored weights cannot be detected by hashing.** A signature proves who published a model, not that the model is safe. Trust lists and provenance are the defence.
- **The MVP has a single point of trust.** Every mirror-attested install rests on OpenFace's two witness keys, both run by the OpenFace project, which was days old when llmnet adopted it (created December 10, 2026). So llmnet also asks Hugging Face whether the signed files are at the signed commit, and a stolen or misused key is not enough by itself. It would still be enough if Hugging Face gave no answer and the user's policy allows that, and no transparency log would reveal the misuse. See [Resolving the single point of trust](#resolving-the-single-point-of-trust).
- **Seeders in clearnet mode are visible.** Users must opt in to seeding, and the client must say this clearly.
- **No anonymity yet.** Peers, trackers and web seed hosts see the IP address of anyone downloading or seeding. Anonymous modes are [later work](#anonymity).

## Architecture overview

The system is a Go core with pluggable transport back ends. The agent talks only to the MCP server. The core resolves names, applies trust policy, gets a person's approval, and verifies every file against its OpenSSF signature bundle. Transport back ends only fetch bytes and are never trusted.

```mermaid
flowchart TB
    agent["Coding agent<br/>(Claude Code, others)"] --> mcp

    subgraph core["llmnet core (Go, unprivileged)"]
        direction TB
        mcp["MCP server<br/>local, stdio only<br/>typed data, no cards"] --> resolver["Resolver + policy<br/>name to model ID<br/>signature, log and trust checks"]
        resolver --> broker["Fetch broker<br/>picks back ends<br/>re-verifies every file"]
        broker --> pipeline["Install pipeline<br/>quarantine, verify<br/>sandboxed parsers"]
        pipeline --> store["Model store<br/>read-only files"]
    end

    subgraph backends["Transport back ends (untrusted)"]
        bt["BitTorrent v2<br/>Go, built in<br/>anacrolix/torrent"]
        web["HTTPS web seeds<br/>Go, built in"]
    end

    broker --> bt & web
    bt --> swarms["BitTorrent swarms<br/>(including OpenFace)"]
    web --> hf["Upstream mirrors<br/>(e.g. Hugging Face)"]
    resolver --> logs["Rekor, llmnet logs,<br/>trust lists"]
    pipeline -- "install?" --> approval["Human approval<br/>OS prompt, outside<br/>the agent's reach"]
    store -- reads files --> inference["Inference tools<br/>llama.cpp, vLLM, Ollama"]

    style pipeline stroke-width:3px
```

The install pipeline is highlighted because it is where untrusted bytes become files on disk. It is the most security-critical part of the system. Because the core re-hashes every file, a buggy or hostile back end can waste bandwidth but cannot get an unsigned file installed.

## Transport back ends

llmnet doesn't depend on any single transport. The core asks a back end for files by SHA-256 and checks everything that comes back. BitTorrent v2 is the default and joins existing swarms, including OpenFace's. HTTPS web seeds are the fallback. A [native back end](#native-back-end-rust-sidecar) can be added later.

| Back end | Language | Role | Strengths | Limits |
| --- | --- | --- | --- | --- |
| BitTorrent v2 (default) | Go, built in ([anacrolix/torrent](https://github.com/anacrolix/torrent)) | MVP transport | Joins existing swarms, including OpenFace's. Mature DHT, hybrid v1+v2 torrents, web seeds | BitTorrent only obfuscates traffic, it doesn't really encrypt it. Not safe over Tor. Dedupes whole files only |
| HTTPS web seeds | Go, built in | Bootstrap and fallback | Works with zero peers. Can use upstream Hugging Face URLs | Centralized. The host sees who downloads |

### Back-end interface

- **Request.** The core sends a list of files (path, size, SHA-256) plus hints from the metadata attestation: the BitTorrent v2 infohash and web seeds. It also sends a quarantine directory and bandwidth limits.
- **Response.** Progress events, file-complete events and peer statistics. A back end never makes a trust decision.
- **Seeding.** The core tells each back end which verified files it may serve.
- **Plug-in boundary.** Built-in back ends implement a Go interface.
- **Verification.** The core re-hashes every file after a back end finishes, whichever back end delivered it.

### BitTorrent v2 back end

- Built on anacrolix/torrent: hybrid v1+v2 (BEP 52), Mainline DHT, BEP 19 web seeds, trackers and uTP.
- **OpenFace compatibility.** OpenFace packs each Hugging Face commit into a deterministic torrent. llmnet joins those swarms by infohash, or derives the infohash itself with OpenFace's published packing rules. It never trusts OpenFace's catalog or witness keys: a file counts only if it matches the publisher's OMS digests.
- llmnet clients that opt in to seeding serve only models they have verified, which adds seeders to the shared swarms.

### Model identity and storage

- A model is identified by its model ID, the SHA-256 of its canonical file list. Infohashes are only transport hints.
- The local store dedupes whole files across models.
- Models are assembled into normal files (safetensors, GGUF) by reflink or hard link, so inference tools read ordinary files.
- Seeding is opt-in, within disk and bandwidth limits the user sets.

### Detecting network interference

ISPs, routers, security software and corporate proxies sometimes block or intercept the hosts a client depends on: catalogs, web seeds, Sigstore and logs. Without a check, the user sees only an opaque TLS error or a stalled download. The client checks these hosts and says plainly when it is being blocked, what kind of block it is, and what to do about it.

| Status | What the client sees | Typical cause |
| --- | --- | --- |
| `block_page` | The HTTPS port answers in plain HTTP, usually with a redirect to a warning page | An ISP "safe browsing" filter, such as Xfinity Advanced Security |
| `tls_intercepted` | TLS completes, but the certificate isn't valid for the host | A filtering proxy, antivirus or corporate firewall that substitutes its own certificate |
| `dns_blocked` | A public host resolves to 0.0.0.0, loopback or a private address | A DNS filter or sinkhole |
| `unreachable` | DNS failure, refused or reset connection, or timeout | The host is down, or a block the client can't identify |

- **When it runs:** before a fetch, on the magnet link's web seed hosts; on demand with `llmnet netcheck`; and for agents through the `check_network` MCP tool.
- **Not a security control.** Every file is still verified against its signature bundle, so interception can slow or stop a download but can't change what gets installed.
- **Block pages are untrusted.** Only the redirect's host and path are reported, with the query string removed (it can carry tokens). Page content never reaches the agent.
- **Advice.** Known filters get specific advice. For example, Xfinity lets the account holder allow a site for an hour at a time in the Xfinity app. Unknown filters get generic advice.
- **What the client does next.** It carries on with BitTorrent peers when web seeds are blocked, and tells the user the download may be slow if the swarm is thin.

## Cryptography

Every primitive is a current standard. Key exchange is post-quantum hybrid wherever llmnet controls the link. Publisher signatures use the OpenSSF Model Signing standard so that existing tools can verify them. That standard has no post-quantum algorithm yet, and we accept the gap for now in exchange for interoperability. Signatures and key exchange are versioned, so algorithms can be swapped later.

| Purpose | Algorithm | Notes |
| --- | --- | --- |
| Peer link encryption | BitTorrent protocol obfuscation only | Integrity relies on OMS digests, not the link |
| Key exchange | X25519 + ML-KEM-768 hybrid (FIPS 203) | Logs, catalogs and web seeds. Go's `crypto/tls` enables it by default. Protects against traffic recorded now being decrypted later |
| Publisher signatures | OpenSSF Model Signing (Sigstore bundle with a DSSE envelope and an in-toto statement) | Sigstore keyless certificates, a private key, a certificate, or a PKCS#11 hardware key. Post-quantum signatures are added when OMS supports them (see Open questions) |
| Content hashing | SHA-256 per file (the OMS default) | |
| Transparency log | Sigstore Rekor for keyless signatures, plus an llmnet log (RFC 9162-style Merkle log) for key-signed models, trust lists and yanks | Log checkpoints are signed by the log and countersigned by witnesses |
| Local key storage | OS keychain, Secure Enclave or TPM where available | Publisher keys can live on a hardware key (FIDO2 or YubiKey via PKCS#11) |

### Rules

- Don't invent any cryptography or signature formats. Use audited libraries: `crypto/tls` and `crypto/mlkem`, sigstore-go and in-toto-golang, with the `model_signing` reference implementation as the source of test vectors.
- Every signed object carries an algorithm identifier and a version. Clients refuse unknown or deprecated algorithms.
- Publisher key rotation and revocation are entries in the transparency log, signed by the old key or by a pre-committed recovery key.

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
- **Several independent logs** can run. From Phase 2, a model must appear in Rekor or in at least one llmnet log the client trusts before it installs. Until then only keyless signatures are checked against a log (Rekor): key-signed bundles and OpenFace witness signatures install without one.
- **Witnesses** (independent servers) cosign log checkpoints, so a log can't show different histories to different users.
- A log can't block a publisher it doesn't like: publishers can use any log, and clients can trust several.

### Human-readable names

- Names look like `<publisher-handle>/<model>@<version>`, for example `qwen/Qwen3-32B@2026-06-01`.
- A name resolves to a model ID through a signed record from that publisher (BEP 46 mutable DHT item) that is also logged. The log entry is what makes it trusted.
- Handles aren't globally unique. A trust list maps handles to publisher keys, much like a package repository's signing keys.

### Trust tiers

Every model is placed in one of three tiers, and every search result, approval prompt and `inspect_model` response shows the tier. Few labs sign their releases in the OMS format yet, so the mirror-attested tier gives the network useful models from day one without pretending they're publisher-signed.

| Tier | What it proves | Who signs | Default for agents |
| --- | --- | --- | --- |
| **Publisher-signed** | The model's publisher released exactly these files | The publisher: a Sigstore keyless identity bound to its org, or a key on a trust list | Can install after human approval |
| **Mirror-attested** | A trusted witness checked that these files match a specific upstream commit (for example, Hugging Face `repo@commit`) | A witness on the user's trust list: an llmnet witness, or OpenFace's witnesses through an adapter | Can install after human approval. Results are flagged, and a policy can require `publisher_signed` |
| **Unverified** | Only that the files match their hashes | Nobody trusted | Never installed by agents. A human can override in `any` mode |

- **Same files, many signatures.** A model ID covers only the files, so a publisher signature and several mirror attestations can all point at the same model ID. When a publisher later signs a mirrored model, the model moves up a tier with no re-download.
- **What mirror attestation doesn't prove.** It inherits the upstream account's risk. If a Hugging Face account is compromised, a witness faithfully attests the bad files. The approval prompt says so.
- **llmnet witnesses** sign the same two documents a publisher would: an OMS bundle signed with the witness's key, plus a metadata attestation with `"attestation": "mirror"` and the upstream commit. Witness signatures go to the llmnet log like any other.
- **OpenFace adapter.** OpenFace manifests carry Ed25519 witness attestations over per-file SHA-256 digests. If the user's trust list includes OpenFace's witness keys, the adapter checks those signatures and maps the files to a model ID at the mirror-attested tier. It doesn't trust the OpenFace catalog for anything else.

### Resolving the single point of trust

A mirror-attested model should not rest on one party. In three steps:

1. **Now: check the upstream too.** Before a person is asked, llmnet compares the witness-signed files with the signed commit on Hugging Face: the listed SHA-256 for large files, and a hash of the downloaded file for small ones. A difference is always refused. If there is no answer (unreachable, or the repo or commit is gone), the request is refused unless `allow_unconfirmed_upstream = true` is in the policy file, and then the person approving is told. Hugging Face learns the IP address and which model was asked about. This doesn't help if the publisher's Hugging Face account is compromised.
2. **Phase 2: require agreement.** Accept a mirror-attested model only when two independent operators have signed it. Operators are counted, not keys, so OpenFace's two keys count once. Witness signatures go to a transparency log, so misuse can be detected. Today any one trusted witness is enough, so adding witnesses before this rule would add risk. llmnet runs no witness of its own until then.
3. **Over time: publisher signatures.** A publisher-signed model needs no witness. This depends on labs signing their releases, which few do today.

### Trust lists

- A trust list is a signed document listing publisher keys, with optional notes such as "official upstream" or "community quantizer". It can also list specific manifests to block.
- Users subscribe to one or more lists. The client ships with a default list kept by project maintainers. It covers upstream labs with verified bindings and a few well-known quantizers.
- Install policies set a minimum trust tier: `publisher_signed`, `mirror_attested` (the default for agents, with a person's approval every time), or `any` (humans only). Automatic installs, which skip the prompt, always need `publisher_signed`.
- Lists are themselves logged, so changes to them are public.
- **Format.** A JSON document signed as a Sigstore bundle (DSSE + in-toto statement) with its own predicate type, so it can't pass as a model signature. It carries a version that only goes up, an expiry (90 days) that catches stale or replayed lists, publishers (keyless identity and issuer, or a key), witnesses (name and key), a license allowlist and blocked model IDs.
- **Signing the default list.** Keyless, from a GitHub Actions workflow in a separate `llmnet-trust` repository with protected branches and required review. The client pins that workflow identity, and each signing is logged in Rekor. One offline hardware key, also pinned, is kept only to replace a compromised workflow identity or push an urgent block. A TUF repository for key rotation and rollback protection comes in Phase 2.

## Model manifest format

A model version is described by two signed documents, both in standard in-toto and Sigstore formats. llmnet doesn't define its own signature format.

1. **OMS signature bundle (`model.sig`).** This is produced by OpenSSF Model Signing, unchanged. Its in-toto statement lists every file and its SHA-256 digest. Anyone can verify it with the stock `model_signing verify` tool, without llmnet.
2. **llmnet metadata attestation (`llmnet.intoto.json`).** This is a DSSE-signed in-toto statement that carries what OMS doesn't: license, provenance, model facts and web seeds. Its subject is the digest of the OMS bundle, so the two can't be separated. It is signed by the same identity.

A model's **model ID** is the SHA-256 of its canonical file list: each file's path and SHA-256, sorted by path, exactly as in the OMS `resources` list. Signatures attach to a model ID, so a publisher signature and mirror attestations can cover the same files (see Trust tiers). A client trusts nothing about a model that isn't in a signed document covering its model ID.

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
      "web_seeds": ["https://huggingface.co/Qwen/Qwen3-32B-Instruct/resolve/a1b2c3/"]
    },
    "card": { "sha256": "…", "path": "README.md" },
    "evals": [{ "name": "…", "url": "…" }]
  }
}
```

The `transport` block is a set of hints only. Integrity always comes from the OMS file digests, whatever transport delivered the bytes.

### Validation rules

- Both documents must verify against the same signer identity. That identity sets the trust tier: a trusted publisher gives *publisher-signed*, a trusted witness gives *mirror-attested*. See [Transparency log](#transparency-log) for when the signature must also be logged.
- **OpenFace models are the exception.** They have neither document, only a witness-signed OpenFace manifest listing every file's SHA-256, the upstream commit and a license. The adapter takes all three from that manifest. The signature covers the license, but the witness doesn't vouch that it is correct.
- Every file in the OMS `resources` list must match on disk after download. A file present on disk but missing from the list fails the install.
- `format` must be `safetensors` or `gguf`. Models containing `.bin`, `.pt`, `.pkl`, `.py` or any other executable files are rejected.
- Only data and documentation files may accompany the weights: `.json`, `.txt`, `.md` and `.jinja` files, tokenizer data (`.model`, `.tiktoken`), images, and license, notice, readme and use-policy files. Anything unrecognised is refused. JSON files and safetensors headers are limited to 100 MB.
- **Derived models** (quantizations, fine-tunes, merges) must set `derived_from` to the parent's model ID. They must also set `transform`, for example `{"tool": "llama.cpp quantize", "version": "b6123", "params": "Q4_K_M"}`, so anyone can rebuild the model and check the result.
- Chat templates (Jinja) are treated as untrusted. Inference tools must render them in a sandbox, which is a known risk in llama.cpp and transformers.
- If OMS later adds model-card predicates to its own statement, llmnet will move matching fields there and keep the attestation for the rest.

## MCP server interface for coding agents

This is the part of llmnet nothing else provides. Existing MCP servers for local models (ollama-mcp, LM Studio MCP Bridge, Local AI MCP) wrap central hubs. None of them downloads peer-to-peer, checks who published a model, or requires a person to approve installs. The MCP server and the install pipeline behind it get the most design and review effort.

The MCP server runs locally next to the daemon. It gives agents structured, typed data and never free text that an agent might follow as instructions. Installing a model needs a human's confirmation unless the user has set a policy that allows it.

### Tools

A *model ID* is the SHA-256 of a model's canonical file list (see Model manifest format). Every result carries its trust tier.

| Tool | Inputs | Returns | Side effects |
| --- | --- | --- | --- |
| `search_models` | query, filters: architecture, max parameters, max size GB, format, quantization, license, task, `min_tier` (default from policy: `mirror_attested`) | List of model summaries: name, version, publisher, trust tier, size, format, license, model ID | None |
| `inspect_model` | name or model ID | Full manifest fields, trust path, log inclusion status, provenance chain, peer and seeder count, estimated download time | None |
| `check_fit` | model ID, optional target device | Whether it fits in local VRAM and RAM at its quantization, and the disk space needed | None (reads hardware info) |
| `install_model` | model ID, destination (default: managed store), `dry_run` | A job ID, plus the confirmation prompt shown to the user | Downloads after the user confirms |
| `install_status` | job ID | Progress, speed, peers, verification state | None |
| `verify_model` | path or model ID | Hash, signature and log checks, each pass or fail | None |
| `model_id` | directory | Its model ID and file list, always unverified | None |
| `list_installed` | none | Installed models with paths and model IDs | None |
| `get_model_path` | model ID | Local path plus suggested settings for llama.cpp, vLLM or Ollama | None |
| `remove_model` | model ID | Confirmation | Deletes after the user confirms |
| `check_network` | optional subset of the services llmnet depends on | Per host: `ok`, `block_page`, `tls_intercepted`, `dns_blocked` or `unreachable`, with advice for the user | None |

`install_model` also takes a repo name, or the path of a signed manifest with its `.torrent`.

### Agent-safety rules

1. **No free text from publishers goes into tool results.** Model cards are summarized into fixed fields such as license, intended use and languages, and stay readable only through the human UI. A `card_url` field lets a person open it.
2. **Fields that might contain text are fenced.** Names and descriptions are length-limited, stripped of control characters, and marked as `untrusted_text` in the schema.
3. **Every install is confirmed by a person**, outside the agent. The confirmation shows the name, trust tier, publisher or witness, trust path, size and license, through the OS notification system or the client UI. It is never a tool result the agent can answer.
    - In standard mode, a desktop window or `llmnet approve <job>` approves. In higher-security mode, approving needs the user's password or fingerprint: polkit on Linux, Authorization Services on macOS, or `sudo llmnet approve <job>` without a desktop. A click alone is never enough there, since user processes can click dialogs or send keystrokes.
    - On macOS the custom right caches nothing (`timeout 0`), and the daemon checks its definition before every approval and refuses if it differs: any local user can register a right that doesn't exist yet.
    - The details window shows a short code that the authentication prompt repeats. Approvals expire after 10 minutes and cover one job and one model ID.
    - The daemon treats every caller as possibly an agent. It can't reliably tell an agent from a person, so it doesn't try: installs outside policy, policy and trust changes, and removals need an approval whoever asks.
4. **Policy file.** `~/.config/llmnet/policy.toml` can allow automatic installs only from specific trust lists, below a size limit and under specific licenses. Agents can't edit it through MCP. In higher-security mode it is `/etc/llmnet/policy.toml`, owned by the `llmnet` user, so agents can't edit it from a shell either. `allow_unconfirmed_upstream` (default false) is described under [Resolving the single point of trust](#resolving-the-single-point-of-trust).
5. **The caller chooses the model, not the trust or the sources.** The daemon checks signatures against its own trust list, never a key the request carries, and takes web seeds and trackers from the signed manifest. A supplied `.torrent` only counts if it matches the signed infohash.
6. **Never runs code.** No tool runs a script, sets up a Python environment, or follows `trust_remote_code`.
7. **Rate limits and audit log.** Every MCP call is logged locally with the requesting client's name. The caller's uid and process name are labels for the log, never authorization.
8. **Paths and hosts are limited.** An agent can't use llmnet to reach what it couldn't otherwise. Tools that take a path read only the model store and folders the user named with `llmnet mcp --allow-dir`. `check_network` checks only the services llmnet depends on.
9. **Local only.** The MCP server listens on stdio or a Unix socket, so an agent's searches are never exposed over the network.

### Search index

Search runs on the user's machine. The client downloads OpenFace's whole catalog dump (about 580 KB in December 2026) and searches it locally, so queries never leave the machine and search works offline. The catalog is untrusted: a result shows `unverified` until its manifest's signatures are checked locally, and the top results are checked on demand. Models with pickle or code files are hidden unless asked for. Hugging Face metadata may enrich results later.

### Daemon API

The CLI and the MCP server are clients of the daemon over gRPC on a Unix socket (`llmnet.daemon.v1`), with the same library and pinning rules as the sidecar. In standard mode the socket sits in a private per-user directory; in higher-security mode it is `/run/llmnet/daemon.sock`, and allowed users are checked from peer credentials. `install_status` streams progress.

### Security modes

A coding agent with a shell runs as the user, so it can do whatever the user can. Where the daemon runs decides whether approvals hold against such an agent.

| Mode | Daemon runs as | Store, policy and trust list | Approval holds against | Setup |
| --- | --- | --- | --- | --- |
| **Standard** (default) | The user | Under the user's home | Agents limited to MCP | None; no root needed |
| **Higher security** (opt-in) | A dedicated `llmnet` system user | Owned by `llmnet`; users reach them only through the daemon's socket | Agents limited to MCP, and agents with a shell as the user | `llmnet setup --system`, root once |

- Both modes run the same daemon and API; only ownership, paths and the approval channel differ.
- Neither mode protects against an agent that has root or password-less `sudo`.
- `llmnet status`, the approval prompt and `inspect_model` show which mode is running and what it does not protect against. In standard mode the first run says so plainly.
- Moving from standard to higher security migrates the store and re-verifies every model.

### Example agent flow

1. The agent calls `search_models` with "coding model, ≤16 GB VRAM, Apache-2.0".
2. It calls `check_fit` on the top three results and picks the one that fits.
3. It calls `install_model`. The user sees a prompt and approves it.
4. The agent polls `install_status`, then calls `get_model_path` and writes the inference config.

## Install pipeline and client-side security

An install moves through fixed stages, and any failure stops it with nothing written outside quarantine. A model becomes visible to inference tools only after every check passes.

1. **Resolve.** Name to model ID, through a trusted log entry.
2. **Policy check.** Trust list, license, size and format against the user's policy. Untrusted means stop.
3. **Human confirmation**, unless the policy allows an automatic install.
4. **Fetch into quarantine.** The chosen back end writes into a quarantine directory. Pieces are verified as they arrive (BitTorrent v2 SHA-256 piece hashes, or BLAKE3 for the native back end), and peers that send bad data are banned.
5. **Assemble and verify.** Every file's SHA-256 must match the OMS bundle, and no extra files may be present. The OMS signature and the metadata attestation are checked again.
6. **Static checks**, run in a sandboxed parser process:
    - safetensors: the header is valid JSON under 100 MB, and tensor offsets are in bounds and don't overlap.
    - GGUF: the version is supported, metadata counts and string lengths are bounded, and tensor offsets are in bounds. These checks target known GGUF parser bugs.
    - Config and tokenizer JSON follow the schema. Chat templates are parsed, but never rendered here.
    - No file outside the allowlist.
7. **Promote.** Move or link the files into the model store as read-only, and record them in the local install log.

### Hardening

- The parser and verifier run as a separate process without network access, sandboxed with seccomp on Linux, sandbox-exec on macOS and AppContainer on Windows.
- No telemetry, crash reports or update checks.
- The daemon never runs as root. In standard mode it runs as the user; in higher-security mode, as a dedicated unprivileged `llmnet` user (see Security modes). Seeding serves only verified chunks.
- **Reproducible builds and signed releases** for the client itself. Releases are logged in the same transparency log, so the client's own supply chain is checkable.
- `govulncheck` runs in CI, with a minimal dependency policy.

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
| BitTorrent v2 only | Mature clients, huge seeder base | Adopted as the default back end. It lacks real encryption, Tor safety and chunk dedupe, so a [native back end](#native-back-end-rust-sidecar) stays as later work |
| Fork OpenFace | Working network and code on day one | Its code changes daily, so a fork would fall behind immediately. We'd also inherit its central catalog and built-in witness keys. Instead, join its swarms and contribute upstream |
| Native transport only | Full control, post-quantum encryption and Tor everywhere | Months of work, and a new swarm starts with no seeders. Kept as later work |
| Rust throughout | One language. iroh, Arti and Hugging Face's parsers are native | No mature Rust BitTorrent v2 library. C++ libtorrent bindings would complicate the build. Rust is used for the native sidecar instead |
| A central signed index (like a Linux package repository) | Simple and fast | Single point of control and takedown. A log with several operators keeps the simplicity and removes the single point |
| Nostr as the only registry | Simple signed events relayed by anyone | No guarantee of a single history. Kept for announcements and gossip, [later](#nostr-gossip) |

**When a blockchain would make sense:** if the project later needs global, censorship-resistant name ownership (for example, first come first served handles), then anchoring periodic log checkpoints to a public chain is a cheap add-on. It doesn't need a project token.

## Roadmap and MVP milestones

The MVP is Phase 1: a coding agent installs a publisher-signed model from existing BitTorrent swarms, with a person approving it. Trust infrastructure comes next. The [appendix](#appendix-later-work) work comes last, because it adds privacy and efficiency rather than safety.

```mermaid
flowchart LR
    p0["<b>Phase 0 · Spike</b><br/>OpenFace swarm interop<br/>OMS verify in Go<br/>Go core + MCP skeleton"]
    gA{{"Gate A:<br/>signed model installed<br/>from an OpenFace swarm"}}
    p1["<b>Phase 1 · Agent MVP</b><br/>MCP server<br/>Install pipeline<br/>BitTorrent v2 + web seeds<br/>Static default trust list<br/>Mirror-attested tier"]
    gB{{"Gate B:<br/>security review"}}
    p2["<b>Phase 2 · Trust</b><br/>llmnet log + witnesses<br/>Trust and block lists<br/>Rekor checks<br/>Publisher tooling"]
    gC{{"Gate C:<br/>two independent<br/>log operators"}}
    p3["<b>Phase 3 · Later work</b><br/>See the appendix<br/>External audit"]
    rel(["1.0 release"])

    p0 --> gA --> p1 --> gB --> p2 --> gC --> p3 --> rel
```

Each gate is a go or no-go review.

- **Gate A:** the Go core verifies an OMS-signed model and installs it from an OpenFace swarm end to end.
- **Gate B:** an outside security review of the install pipeline, the parser sandbox and the MCP server, done before the MVP is announced.
- **Gate C:** at least two independent operators are running logs and witnesses.

| Phase | Scope | Gate | What takes longest |
| --- | --- | --- | --- |
| **0 · Spike** (done) | Interoperate with OpenFace swarms, verify OMS signatures in Go, and build the skeleton of the core and MCP server | A signed model installs from an OpenFace swarm | Getting sigstore-go to verify real OMS bundles, and joining an OpenFace swarm |
| **1 · Agent MVP** (in progress) | MCP server, install pipeline, BitTorrent v2 and web seeds, a static default trust list, and the mirror-attested tier | External security review | Sandboxing and approval prompts across platforms, testing against real multi-GB swarms, and waiting for the external reviewer |
| **2 · Trust** | llmnet log and witnesses, trust and block lists, Rekor checks, and publisher tools | Two independent log operators | Running logs, witnesses and gossip, and finding a second log operator |
| **3 · Later work** | The [appendix](#appendix-later-work) and an external audit | 1.0 release | Integrating iroh and Arti, the sidecar contract, and testing over Tor |

Coding agents speed up the parts that are mostly writing code: the MCP tools, CLI, signature checks, parsers, tests and fuzzing. They don't shorten the waiting: downloading real models over real swarms, cross-platform sandbox quirks, external security reviews, and coordinating with OpenFace and log operators.

**Stack.**

- **Go core:** [anacrolix/torrent](https://github.com/anacrolix/torrent), [sigstore-go](https://github.com/sigstore/sigstore-go), [in-toto-golang](https://github.com/in-toto/in-toto-golang), the official [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk), and Go's `crypto/tls`, which uses X25519MLKEM768 by default.
- **UI:** a CLI first, then a desktop app later.

## Open questions

- [ ] **Project name.** `llmnet` in this doc is a placeholder.
- [ ] **OpenFace collaboration.** Will its maintainers accept a field for publisher OMS signatures, and agree that llmnet clients seed its swarms?
- [ ] **Who runs the first logs and witnesses?** We need at least two independent operators at launch.
- [ ] **Who maintains the default trust list?** We need a governance model before 1.0.
- [ ] **Hugging Face relationship.** Ask whether it would cooperate (mirroring, identity binding through its API) or whether we should only reference it as a web seed.
- [ ] **Legal review** of seeder liability, export controls and EU AI Act distributor duties.
- [ ] **Post-quantum publisher signatures.** OMS and Sigstore don't offer ML-DSA yet. Track Sigstore's post-quantum work, and decide whether to add an optional ML-DSA co-signature in the metadata attestation before then.
- [ ] **Reliance on public Sigstore.** Keyless signing depends on Fulcio and Rekor, which the Linux Foundation runs. Decide whether llmnet logs should mirror or witness Rekor checkpoints.
- [ ] **Who runs the first llmnet witness?** Decided 2026-12-14 for the MVP: none; it relies on OpenFace's witnesses. Still open: who runs the two independent ones needed by Phase 2.
- [ ] **Signals for backdoored or poisoned models.** Is there anything practical beyond provenance? Track research on weight scanning and behavioural evals.

## Appendix: later work

None of this is needed for agent-safe installs, so it waits until after the MVP and the trust work (Phase 3). It adds privacy and efficiency.

### Native back end (Rust sidecar)

An optional back end for privacy and efficiency. It starts a new swarm, so it has few seeders at first.

- **Transport.** iroh provides QUIC with hole punching and relay fallback, and TLS 1.3 with X25519 + ML-KEM-768 key exchange.
- **Discovery.** iroh discovery plus Mainline DHT records, with mDNS on the local network.
- **Anonymity.** Arti is embedded for the anonymous modes (see [Anonymity](#anonymity)).

It implements the same back-end interface as BitTorrent, and also takes BLAKE3 roots as hints and an anonymity mode. It runs as a separate process:

- **Plug-in boundary.** The Rust sidecar, and any third-party back end, implements the same contract as the built-in back ends, as a gRPC service defined in a versioned `.proto` file. The core starts and supervises it, under three rules:
  - **No socket file.** The core creates a connected socket pair and passes one end to the sidecar at launch. Nothing listens at a filesystem path, so another local process, such as a coding agent running as the same user, can't connect to the sidecar and get around the core's policy. On Windows the core passes an inherited handle the same way.
  - **Control only.** gRPC carries requests, progress and events. The sidecar writes file bytes straight into the quarantine directory, so model data never streams through gRPC and its message-size limits don't apply.
  - **Pinned and scanned.** grpc-go, tonic and prost versions are pinned, and `govulncheck` and `cargo-audit` run on both sides in CI.
- **Isolation.** The sidecar runs as its own process with its own sandbox profile: network access, and write access only to the quarantine directory.

Its stack is [iroh](https://github.com/n0-computer/iroh), arti-client and blake3. Native peers authenticate with short-lived Ed25519 keys, over TLS 1.3 inside QUIC.

### Chunk dedupe

- **Chunks.** Files are split into content-defined chunks of about 4 MiB (FastCDC), addressed by BLAKE3. Verified streaming (Bao encoding) catches a bad peer on its first bad 16 KiB.
- **Dedupe.** A fine-tune that changes only some tensors shares every unchanged chunk with its base model. The local store keeps chunks for the native back end.

### Anonymity

Anonymity is a mode the user picks, with an honest cost. Encrypting each link hides content but not who talks to whom, so hiding metadata needs onion routing. Onion routing is slow, and moving hundreds of gigabytes over it strains a volunteer network.

| Mode | Downloader IP visible to | Seeder IP visible to | Expected speed | Use when |
| --- | --- | --- | --- | --- |
| Standard | Peers, trackers | Peers, trackers | Line rate | Nothing sensitive about what you download |
| Private download | Nobody in the network | Peers (seeders stay on clearnet) | 2–20 MB/s | You want to hide what you fetch |
| Full onion | Nobody in the network | Nobody in the network | 0.5–5 MB/s | High-risk users and seeders |

Speeds are rough estimates to check in testing.

#### How private download works

- The anonymous modes use the **native Rust sidecar**, which embeds **Arti** (Tor in Rust). DHT lookups, log and catalog queries, and native chunk fetches all go over Tor.
- The BitTorrent back end is switched off. HTTPS web seeds can still be fetched over Tor.
- Chunks are fetched from many seeders at once, each over its own Tor circuit. Fetching in parallel makes up for the speed of each circuit.
- Seeders don't learn who is downloading. They only see Tor exit or rendezvous traffic.
- **Optional:** support Tor Conflux (multipath circuits), and an I2P transport as an alternative.

#### Full onion mode

- Seeders publish an onion service address in the DHT instead of an IP address.
- Downloader and seeder meet at a rendezvous point, and neither learns the other's IP.
- **Bandwidth etiquette.** Throttle full-onion seeding by default, and encourage onion seeders to also run a Tor relay.

#### Fingerprinting and leaks to avoid

- Rotate peer IDs per session in anonymous modes, so sessions can't be linked. Never reuse a clearnet peer ID over Tor.
- Fetch chunks in random order across peers, so the download pattern doesn't identify the model.
- BitTorrent stays off because over Tor it leaks addresses and overloads the network.
- Send catalog and web seed traffic over Tor, so a local filter can't see or block it.
- Tor does not defeat traffic correlation by an adversary who watches both ends.

### Nostr gossip

- **Gossip.** Clients exchange the latest checkpoints over the DHT and Nostr, and flag any log that contradicts itself.

### Questions for this work

- [x] **Sidecar protocol.** Decided 2026-12-13: gRPC, for a written contract that third-party back ends can build against, plus deadlines, cancellation and streaming. It runs over a socket pair passed at launch, never a socket file, and carries control messages only. See *Plug-in boundary* above. Considered and rejected: framed messages over stdio (simpler and private by default, but a homemade contract) and ttrpc (lighter, but a smaller ecosystem).
- [ ] **Native back end: chunk size and chunking method.** FastCDC at 4 MiB versus fixed chunks aligned to tensor boundaries. Measure the dedupe ratio on real fine-tune and quantization families (Llama, Qwen, Mistral).
- [ ] **Is Tor bandwidth acceptable?** Ask the Tor Project before shipping full onion seeding by default.
