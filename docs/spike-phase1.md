# Phase 1 plan: Agent MVP

Status: **planning**, started 2026-12-13. Phase 0 is done: see
[spike.md](spike.md).

**Goal.** A coding agent finds a model, asks to install it, and a person
approves the install in a prompt the agent can't answer. The model then
arrives from existing BitTorrent swarms and web seeds, is verified against
a publisher signature or a trusted witness, passes sandboxed file checks,
and lands read-only in the local store.

**Gate B** ends the phase: an outside security review of the install
pipeline, the parser sandbox and the MCP server, done before the MVP is
announced.

## Starting point

What Phase 0 already gives Phase 1, and what it showed.

| Piece | State after Phase 0 |
|---|---|
| Model ID, OMS verification | Done: key-based and keyless (sigstore-go), identity policy |
| OpenFace adapter | Done: witness-verified, mirror-attested |
| Fetch | BitTorrent v2 + web seeds from `.torrent` or magnet, quarantine, per-source byte counts, 50 MB RSS on an 8 GB model |
| Install | Staging re-hash, format allowlist, safetensors/GGUF header checks, read-only store, receipts, tier upgrades |
| MCP server | Read-only tools: `model_id`, `verify_model`, `verify_openface_model`, `list_installed`, `get_model_path`, `check_network` |
| Network checks | Block-page, TLS interception, DNS sinkhole detection |
| Not built | Daemon, approval prompt, policy file, trust list, search, `install_model`, parser sandbox, releases |

Findings that shape this phase:

- **Web seeds carry today's swarms.** On Qwen3-4B, OpenFace's own web
  seed served essentially all 8 GB. The client must work well with HTTP
  sources first and treat peers as a bonus until seeding grows.
- **No lab publishes OMS signatures for catalog models yet.** At launch,
  most installable models will be mirror-attested, so witness trust and
  how the prompt explains it matter more than the design assumed.
- **Many small catalog models carry pickle files**, which the allowlist
  refuses. Search should hide or flag them up front.
- **ISP filters block openface.co** on some home networks, so the client
  must say so clearly instead of failing slowly.

## Decisions to make first

These block the work streams below. Each needs a short write-up in
`design.md` before code.

- [x] **D1 · Who the agent is, as far as the OS is concerned.** Decided
      2026-12-13: two modes, **single-user by default**, with a separate
      OS user as an opt-in **higher-security mode**.
      A coding agent with a shell runs as the user, so in single-user mode
      it can do anything the user can: edit `policy.toml`, run `llmnet
      install --yes`, write to the store.
      - **Standard (default):** the daemon runs as the user and owns the
        store, policy and trust list under the user's home. No root needed
        to install. The approval guarantee holds against agents limited to
        MCP, and the docs and first-run output say so plainly. Install
        approvals still go through the prompt (D2), so an agent using only
        MCP can't skip them.
      - **Higher security (opt-in):** `llmnet setup --system` (needs root
        once) creates an `llmnet` system user that owns the daemon, store,
        policy and trust list. Users and agents reach it only through the
        daemon's socket; changing policy or trust, and approving installs,
        need a person at an OS-level prompt. The guarantee then holds
        against an agent with a shell as the user too (but not one with
        root or `sudo` without a password).
      - Both modes use the same daemon and API; only ownership, paths and
        the approval channel differ. `llmnet status` shows which mode is
        running, and the approval prompt and `inspect_model` say what the
        mode does and doesn't protect against.
      - Moving from standard to higher security migrates the store and
        re-verifies every model; going back is a documented manual step.
- [ ] **D2 · Approval mechanism per platform.** It must need a person and
      must not be answerable from the agent's shell or MCP. Candidates:
      polkit with a desktop agent on Linux; an `osascript` dialog or a
      small signed helper app on macOS; a terminal-only fallback that asks
      for a one-time code shown in the prompt. Decide what counts as good
      enough for the MVP.
- [ ] **D3 · Platforms for the MVP.** Recommendation: Linux and macOS.
      Windows (AppContainer sandbox, toast prompts) moves to Phase 2.
- [ ] **D4 · Trust list format and signing.** A DSSE-signed JSON document
      with publisher identities (keyless identity + issuer, or key),
      witnesses (name + key), a license allowlist and blocked model IDs.
      Decide who holds the signing key and how it is stored (hardware
      key, keyless from a release workflow).
- [ ] **D5 · Where search results come from.** OpenFace's catalog API as
      an untrusted index, with every result verified before it is shown
      with a tier; Hugging Face metadata as a second index; or both.
- [ ] **D6 · Daemon ↔ CLI/MCP protocol.** gRPC over a Unix socket owned by
      the daemon user, with the caller identified by peer credentials, so
      the daemon knows which requests come from an agent. This is a
      different link from the sidecar's (the sidecar gets a socket pair at
      launch; the MCP server is started by the agent, so it has to
      connect).

## Work streams

### 1. Daemon (`llmnetd`)

- [ ] Long-running service: job queue for installs, state directory, the
      store, seeding, and the gRPC API (D6).
- [ ] Two modes (D1). Standard: a systemd user unit and a launchd
      LaunchAgent, state under the user's home. Higher security: `llmnet
      setup --system` creates the `llmnet` user, a system unit or
      LaunchDaemon, and root-owned config and state directories.
- [ ] Migration from standard to higher security, re-verifying every model.
- [ ] CLI and MCP server become thin clients of the daemon. `llmnet
      install` without a daemon stays available for tests and scripts.
- [ ] Jobs survive restarts: resume downloads from quarantine, re-verify
      before promoting.
- [ ] Audit log: every MCP and CLI call with the caller's name and
      process, appended locally (design rule 6). Rate limits per caller.

### 2. Approval and policy

- [ ] Approval prompt per platform (D2). Shows name, tier, signer or
      witness, trust path, upstream commit, size, license, and for
      mirror-attested models what the witness did and did not check.
- [ ] Approvals expire, are bound to one model ID and one job, and are
      logged.
- [ ] Policy file, at `~/.config/llmnet/policy.toml` in standard mode and
      `/etc/llmnet/policy.toml` (owned by the `llmnet` user) in higher
      security mode:
      minimum tier per caller (agents default `publisher_signed`), size
      limit, license allowlist, auto-install rules, `warn` mode for people.
- [ ] `remove_model` also needs approval.

### 3. Trust list

- [ ] Format and signature (D4), with a schema and test vectors.
- [ ] A static default list embedded in the binary and also fetched and
      verified, with a version number that only goes up.
- [ ] First contents: upstream labs' keyless identities where they exist,
      OpenFace's witness keys, and the license allowlist (only licenses
      that allow redistribution).
- [ ] `llmnet trust` commands to show, add and remove lists; agents can't
      change trust over MCP.

### 4. Search, inspect and fit

- [ ] Catalog client (D5) with caching and the network check built in.
- [ ] `search_models`: filters from the design (architecture, max
      parameters, max size, format, quantization, license, task,
      `min_tier`). Models with pickle or code files are hidden unless
      asked for, and flagged.
- [ ] `inspect_model`: signed fields only, trust path, source health
      (seeders, web seeds), estimated download time.
- [ ] `check_fit`: local VRAM/RAM/disk against the model's size and
      quantization.
- [ ] Untrusted text is length-limited, stripped of control characters and
      marked `untrusted_text` in the schema (design rule 2). Fuzz it.

### 5. MCP tools

- [ ] `install_model` (returns a job ID; the approval happens outside),
      `install_status`, `remove_model`, plus the search tools above.
- [ ] `get_model_path` adds suggested settings for llama.cpp, vLLM and
      Ollama.
- [ ] Contract tests: every tool's output schema, no free text, tier on
      every result.
- [ ] Prompt-injection test set: hostile model names, descriptions and
      manifests, checked to come out fenced or refused.

### 6. Install pipeline hardening

- [ ] Parser sandbox: header and JSON checks run in a separate process
      with no network, seccomp and Landlock on Linux, `sandbox-exec` on
      macOS.
- [ ] Full checks from the design: safetensors offsets in bounds and not
      overlapping; GGUF version, bounded metadata counts and string
      lengths, tensor offsets; config and tokenizer JSON schemas; chat
      templates parsed, never rendered.
- [ ] Go fuzz targets for every parser and for manifest, bundle and
      trust-list parsing, run in CI.
- [ ] Store: reflink or hard link from quarantine where the filesystem
      allows, dedupe whole files across models.

### 7. Transport

- [ ] Resume from quarantine after a restart.
- [ ] Ban peers and web seeds that send bad pieces; report them.
- [ ] Bandwidth and disk limits; seeding opt-in, verified files only,
      trusted and not blocked (design: moderation).
- [ ] Prefer `.torrent` over magnet when the catalog has one (Phase 0:
      magnet metadata can stall with one seeder).
- [ ] Baseline: compare with a direct Hugging Face download on the same
      model (left over from Phase 0).

### 8. Witness

- [ ] The mirror-attested tier needs at least one witness at the MVP.
      Either rely on OpenFace's witnesses (already verifiable) or run an
      llmnet witness that checks a Hugging Face `repo@commit` and signs an
      OMS bundle plus a metadata attestation. Decide who runs it (open
      question in the design).

### 9. Releases

- [ ] Reproducible builds for Linux and macOS (amd64, arm64).
- [ ] Releases signed keyless from GitHub Actions, with an SBOM, and
      verifiable with `llmnet verify` itself.
- [ ] Packages: Homebrew tap and `.deb`; install script that checks the
      signature.
- [ ] CI on Linux and macOS runners, plus the existing vet, race tests
      and govulncheck.

### 10. Gate B preparation

- [ ] Update the threat model with D1 and D2, the daemon, and the
      findings above.
- [ ] Review package: architecture, data flows, trust boundaries, how to
      build and test, known limits.
- [ ] Find and book the reviewer (for example through OpenSSF or OSTIF),
      and agree scope and budget.
- [ ] Fix findings; publish the report with the MVP announcement.

### 11. Docs

- [ ] Quickstart for people, and MCP setup snippets for coding agents.
- [ ] Plain-language explanation of tiers, approvals and what verification
      does not catch (backdoored weights).

## Suggested order

1. **Decisions D2–D6** (D1 is decided). Everything else depends on D2.
2. **Daemon, approval and policy** (streams 1–2). This is the safety core;
   build it before anything that lets an agent ask for an install.
3. **Trust list** (3), then **search and MCP tools** (4–5): the first
   end-to-end agent install of a mirror-attested model.
4. **Hardening and transport** (6–7), in parallel with 3–5 where they
   don't overlap.
5. **Witness, releases, docs** (8, 9, 11).
6. **Gate B** (10). Book the reviewer early; it is the longest wait.

## Gate B checklist

- [ ] An agent with only MCP access can't install a model without a
      person's approval, and can't change policy or trust.
- [ ] In higher security mode, the same holds for an agent with a shell
      running as the user. In standard mode, the docs and `llmnet status`
      state that limit plainly.
- [ ] Hostile manifests, names and files are fenced, refused, or crash
      only the sandboxed parser, never the daemon.
- [ ] Fuzzing runs in CI with no open crashes.
- [ ] Signed, reproducible releases.
- [ ] External review done and its findings fixed or documented.
