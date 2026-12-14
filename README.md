# llmnet

> Working name. Status: Phase 0 spike done; Phase 1 (agent MVP) in progress.

Signed model delivery that agents can request and people approve. It uses BitTorrent swarms and HTTPS web seeds. Every model it installs is signed by its publisher or attested by a witness. An MCP server lets coding agents search for, verify and, with a person's approval, install models.

## Why

Nearly all open-weight models are downloaded from a single hub. That makes the hub a single point of failure, a single place where models can be censored or taken down, and a single record of who downloaded what. Moving the bytes is largely solved: projects like [OpenFace](https://github.com/openface-ai/openface) already share weights over BitTorrent. The unsolved part is letting a coding agent install multi-gigabyte files from strangers *safely*. No existing MCP server downloads peer-to-peer or verifies who published a model. That gap is llmnet's focus.

## What it does for people running coding agents

Coding agents increasingly set up their own tools, and a local model is one of them: for offline work, private code, cheap bulk tasks or evals. Today an agent does this through its shell, with `huggingface-cli download`, `ollama pull` or `git lfs`. Nothing in that path checks who published the files, stops pickle files or `trust_remote_code`, asks you before 20 GB lands on your disk, or records what happened. llmnet puts one checked path between the agent and the model.

| Without llmnet: the agent uses its shell | With llmnet: the agent uses MCP tools |
| --- | --- |
| Picks a repo by name. A typo-squatted or compromised account looks the same as the real one | Every result carries a trust tier: signed by the publisher, attested by a witness against an upstream commit, or unverified |
| Reads model cards, which are free text written by strangers, straight into its context | Gets typed fields only (size, license, format, tier); cards are for people. Prompt injection through a model card has nowhere to land |
| Downloads first, finds out later that the model doesn't fit in VRAM | `check_fit` compares size and quantization with your GPU, RAM and disk before anything downloads |
| Pulls whatever the repo holds, including `.bin` pickles and Python code | Only safetensors, GGUF and plain config files are allowed; headers are parsed in a sandbox before anything is promoted |
| Installs without asking, wherever it likes | You approve each install in a prompt the agent can't answer, showing who signed it, the license and the size |
| Leaves files any later process can swap | Models are stored read-only under a content ID, and `get_model_path` re-verifies them before handing over a path |
| Depends on one hub for the bytes | Fetches from BitTorrent peers and HTTPS web seeds, checking every piece, so any source that has the bytes will do |
| Leaves no record | Every call and install is logged locally with the caller's name |

### Concrete gains

- **Fewer wasted downloads.** A wrong 8 GB download is minutes of bandwidth and disk churn; `check_fit` and the format check catch most of those before they start.
- **A model you can name exactly.** The model ID is a hash of the exact files. Put it in a project's config and every teammate, CI job and agent gets byte-identical weights, from any source.
- **An answer to "where did this model come from?"** `inspect_model` shows the publisher or witness, the upstream commit and the trust path. That is what a security or compliance review asks for.
- **Safer autonomy.** An agent can search, check and ask without being watched. A policy file limits what it may ask for (tier, license, size), and every install and removal waits for you. Installing without asking is planned for publisher-signed models, and not built.
- **Less dependent on the hub.** Downloads come from any peer or web seed that has the bytes, and `check_network` tells you when something on the network is blocking or intercepting traffic. Two things still depend on one place today: the catalog comes from OpenFace with no mirror, and a new request is refused if Hugging Face can't be asked about the files, unless your policy allows it.
- **Searches stay on your machine.** The catalog is downloaded and searched locally, so what you look for isn't sent anywhere.

### What it can't promise

- **Bad weights.** A signature proves who published the files, not that the model behaves well. A backdoored model signed by its publisher still installs.
- **An agent with your full privileges.** In the default mode an agent that has a shell as you could bypass the prompt, just as it could run `ollama pull`. The opt-in higher-security mode runs llmnet as its own OS user to close that gap; nothing helps against an agent with root.
- **Working through a hub outage.** See above: already-approved downloads can use other sources, but by default new requests need Hugging Face to answer.
- **Swarm speed today.** In Phase 0 tests, OpenFace's web seed delivered nearly all of an 8 GB model (in about two minutes); peers added little. The peer-to-peer gains grow as people seed.
- **A witness is not the publisher.** For mirror-attested models llmnet checks the witness-signed files against Hugging Face too, so one stolen witness key is not enough. A compromised publisher account would pass both checks.
- **Anonymity.** Peers, trackers and web seed hosts see your IP address when you download, and Hugging Face sees which model you asked to install. Anonymous modes are [later work](docs/design.md#appendix-later-work).

### Status of these features

Phase 0 built the verification, OpenFace interop, fetching, quarantine and read-only store, and read-only MCP tools (`verify_model`, `list_installed`, `get_model_path`, `check_network`). Phase 1 has added a daemon, approval in a terminal or (on macOS) a window, catalog search, `inspect_model`, `check_fit`, `install_model`, removal, a policy file, a parser sandbox and an audit log: see [docs/spike-phase1.md](docs/spike-phase1.md) for what is left.

## Goals

- **Agent-native (the core).** An MCP interface for search, inspection, fit checks, installs and verification. A human confirms every install.
- **Distributed hosting.** No single operator can take down or alter a model.
- **Verifiable integrity.** Every byte is checked against a content hash. Every model is tied to a signed publisher and its upstream source.
- **Modern encryption.** Connections llmnet controls (logs, catalogs and web seeds) use TLS 1.3 with hybrid post-quantum key exchange. BitTorrent traffic is only obfuscated, so integrity never depends on the link.

A native transport with chunk dedupe, Tor anonymity and Nostr gossip are not goals of the MVP. They are [later work](docs/design.md#appendix-later-work).

### Non-goals

Distributed inference or training, hosting closed or license-violating weights, and judging model quality.

## Design at a glance

Full design: [docs/design.md](docs/design.md), covering the threat model, manifest format, MCP tool schemas, install pipeline, legal risks and roadmap.

This is the whole design, not all of it built. Not built yet: seeding, llmnet's own log, subscribed trust and block lists, metadata attestations and automatic installs. [The Phase 1 plan](docs/spike-phase1.md) tracks what is.

| Layer | Choice |
| --- | --- |
| Transport | Pluggable and untrusted. BitTorrent v2 is built in and joins existing swarms, including OpenFace's. HTTPS web seeds are the fallback |
| Content | Only safetensors and GGUF files, deduplicated by whole file |
| Signing | [OpenSSF Model Signing](https://github.com/sigstore/model-transparency) bundles (Sigstore keyless or key-based), plus a signed in-toto attestation for license, provenance and transport hints |
| Crypto | TLS 1.3 with X25519 + ML-KEM-768 key exchange wherever llmnet controls the link. Integrity never depends on the link |
| Registry | Sigstore Rekor for keyless signatures, plus an append-only llmnet log with witnesses for everything else. |
| Trust | Three tiers: publisher-signed, mirror-attested (a trusted witness checked the files against an upstream commit) and unverified. Signed trust lists and block lists that each user subscribes to set which signers count |
| Agents | Local-only MCP server that returns typed data and never raw model cards. Installs need a human's approval |
| Safety | Downloads go to quarantine, are hash- and signature-checked, run through sandboxed format parsers, and then become read-only |

```
Coding agent ──► MCP server ──► llmnet core (Go)
                                  │  resolver + policy ──► Rekor, llmnet logs, trust lists
                                  │  fetch broker ──► BitTorrent v2 (built in) ──► swarms, incl. OpenFace
                                  │               └─► HTTPS web seeds
                                  │  install pipeline (quarantine, verify, sandbox)
                                  └► model store ──► llama.cpp / vLLM / Ollama
                     human approval ◄┘
```

## MCP tools

`search_models` · `inspect_model` · `check_fit` · `install_model` · `install_status` · `verify_model` · `list_installed` · `get_model_path` · `remove_model` · `check_network`

`model_id` and `verify_openface_model` are also provided. Tools that take a path read only the model store and folders you name with `llmnet mcp --allow-dir`, and `check_network` checks only the services llmnet depends on.

## Status

To try it, start with the [quickstart](docs/quickstart.md). [What llmnet checks, and what it can't](docs/trust.md) explains tiers, approvals and where the logs are.

Phase 0 spike done (Gate A passed with a demo publisher key). The Go core computes model IDs; verifies OpenSSF Model Signing bundles, key-based and keyless (Sigstore); verifies OpenFace witness attestations; fetches from BitTorrent swarms and web seeds into quarantine; and installs into a read-only store after re-checking every file. See [docs/spike.md](docs/spike.md).

Phase 1, the agent MVP, is under way: a daemon installs models a person has approved, and the MCP server can request installs but not approve them. See [docs/spike-phase1.md](docs/spike-phase1.md).

```bash
go build ./cmd/llmnet
./llmnet daemon                      # leave running
./llmnet search qwen instruct        # in another terminal
./llmnet request mlx-community/Qwen2.5-0.5B-Instruct-4bit
./llmnet approve <job>
./llmnet remove <model-id>           # also waits for approval
```

On macOS the daemon also asks about each request in a window, with Approve, Deny and Later buttons (`llmnet daemon --window=false` turns it off). In this standard setup, approval holds against an agent that can only use llmnet's MCP tools, not one that can run programs as you.

What the daemon may install is set by `~/.config/llmnet/policy.toml` (`min_tier`, `max_size_gb`, `max_store_gb`, `max_download_mb_per_s`, `licenses`, and `allow_unconfirmed_upstream`, which lets a mirror-attested model be requested when Hugging Face can't be asked); `llmnet trust` shows what is in force. By default it allows permissive licenses such as Apache 2.0 and MIT, plus the Llama and Gemma licenses. `llmnet setup` writes a service file, and `llmnet setup --system` prints a script for a higher-security setup in which approving needs `sudo`, or on macOS your password or Touch ID in a system dialog.

### Approving models for an organization

A registry is a signed list of the exact models your machines may use. Once a machine is given your public key, a model that isn't listed can't be installed, and one that is taken off the list is no longer handed out. See [docs/registry.md](docs/registry.md).

### Moving to higher security

1. Stop your standard-mode daemon and remove its service: `systemctl --user disable --now llmnet` on Linux, `launchctl bootout gui/$(id -u)/org.llmnet.daemon` on macOS, and delete the unit or plist that `llmnet setup` wrote.
2. `llmnet setup --system > setup.sh`, read it, then `sudo sh setup.sh`.
3. `/usr/local/libexec/llmnet/llmnet migrate`, and approve each model it asks about.

Every model is looked up in the signed catalog, verified and approved like a new install. Its files are copied from your old store and hashed again, so nothing is downloaded. Models the catalog no longer lists, or that the new policy refuses, are reported and left behind. Blocks, added witnesses, policy and the registry are not carried over, so set the registry up again first. The old store is not deleted.

To go back, run the undo commands at the top of `setup.sh`; your old store works again if you haven't deleted it. Models installed only in higher security have to be requested again.

## Roadmap

| Phase | Scope | Gate | What takes longest |
| --- | --- | --- | --- |
| **0 · Spike** (done) | Interoperate with OpenFace swarms, verify OMS signatures in Go, and build the skeleton of the core and MCP server | A signed model installs from an OpenFace swarm | Getting sigstore-go to verify real OMS bundles, and joining an OpenFace swarm |
| **1 · Agent MVP** (in progress) | MCP server, install pipeline, BitTorrent v2 and web seeds, a static default trust list, and the mirror-attested tier | External security review | Sandboxing and approval prompts across platforms, testing against real multi-GB swarms, and waiting for the external reviewer |
| **2 · Trust** | llmnet log and witnesses, trust and block lists, Rekor checks, and publisher tools | Two independent log operators | Running logs, witnesses and gossip, and finding a second log operator |
| **3 · Later work** | The [appendix](docs/design.md#appendix-later-work) items and an external audit | 1.0 release | Integrating iroh and Arti, the sidecar contract, and testing over Tor |

Coding agents speed up the parts that are mostly writing code: the MCP tools, CLI, signature checks, parsers, tests and fuzzing. They don't shorten the waiting: downloading real models over real swarms, cross-platform sandbox quirks, external security reviews, and coordinating with OpenFace and log operators.

**Help wanted.** llmnet is looking for contributors, especially people with experience in Go, BitTorrent, Sigstore and supply-chain security, or sandboxing. It also needs **external security reviewers** for the install pipeline, the parser sandbox and the MCP server before the MVP is announced, and independent operators for logs and witnesses in Phase 2. To get involved, open an issue or a discussion.

## Related projects

- **[OpenFace](https://github.com/openface-ai/openface)** shares model archives over BitTorrent v2 and web seeds. It overlaps most with llmnet, and we may build on it.
- **[llama.garden](https://www.reddit.com/r/LocalLLaMA/comments/1v2glcx/torrents_arrived/)** publishes torrents pinned to Hugging Face commits.
- **[sigstore/model-transparency](https://github.com/sigstore/model-transparency)** is OpenSSF's model-signing library. llmnet uses its signature format.
- **[iroh-blobs](https://docs.iroh.computer/protocols/blobs.md)** provides BLAKE3 verified streaming, and is the candidate for a later native transport.
- **[ollama-mcp](https://github.com/rawveg/ollama-mcp)** lets agents manage models through a central hub.

None of these combines P2P distribution with signed provenance and agent installs that require human approval. See [docs/design.md](docs/design.md#related-projects) for the full comparison.

## Security caveat

Hashes and signatures prove *who* published a model and that the bytes weren't changed. They do **not** prove that the weights are free of backdoors. Rely on publisher trust, provenance back to a source you trust, and outside evaluations.

## Stack

- **Go core:** anacrolix/torrent, sigstore-go, in-toto-golang and the official MCP Go SDK.

## License

[Apache-2.0](LICENSE)
