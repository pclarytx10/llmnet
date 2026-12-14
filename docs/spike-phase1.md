# Phase 1 plan: Agent MVP

Status: **building**, started 2026-12-13. As of 2026-12-14, most of what is
still open needs an outside reviewer, a first release, the `llmnet-trust`
repository or a desktop Linux machine; seeding is also unbuilt. Decisions D1–D6 made 2026-12-13. Phase 0 is done: see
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
- [x] **D2 · Approval mechanism per platform.** Decided 2026-12-13.
      - **Standard mode:** a desktop notification and details window,
        approved with its button or `llmnet approve <job>`. It only has to
        be outside MCP; a shell agent could answer it, which is this
        mode's documented limit.
      - **Higher-security mode:** approving needs the user's password or
        fingerprint, never just a click (macOS terminals with
        Accessibility permission can click dialogs; X11 lets any user
        process send keystrokes).
        - Linux: polkit action `org.llmnet.approve`, authentication
          required every time (no `_keep`).
        - macOS: Authorization Services with a custom right that requires
          the session owner to authenticate (password or Touch ID). The
          system draws the dialog and hands the result to the daemon
          (confirmed by the spike).
        - No desktop (SSH, headless): `sudo llmnet approve <job>`.
      - **Both modes:** the details window shows a short code (for
        example `K7-QX`) that the authentication prompt repeats, so the
        person knows which request they approve. Approvals expire after
        10 minutes and are bound to one job and one model ID.
- [x] **D3 · Platforms for the MVP.** Decided 2026-12-13: Linux and macOS,
      amd64 and arm64. Test on current Ubuntu LTS, Debian stable and
      Fedora, and macOS 14+. Windows (AppContainer sandbox, toast prompts)
      moves to Phase 2. Risk noted: macOS `sandbox-exec` is deprecated
      but still works (Chrome uses it); fine for the MVP parser sandbox.
- [x] **D4 · Trust list format and signing.** Decided 2026-12-13.
      - **Format:** a JSON document signed as a Sigstore bundle (DSSE +
        in-toto statement), with its own predicate type so it can't pass
        as a model signature. Fields: a version that only goes up, an
        expiry (90 days) to catch stale or replayed lists, publishers
        (keyless identity + issuer, or key), witnesses (name + key, such
        as OpenFace's), a license allowlist and blocked model IDs.
      - **Signing:** keyless from a GitHub Actions workflow in a separate
        `llmnet-trust` repo with protected branches and required review.
        The client pins that workflow identity in the binary. Each
        signing lands in Rekor, so changes are public.
      - **Emergency key:** one offline hardware key, also pinned, used
        only to replace a compromised workflow identity or push an urgent
        block.
      - **Deferred to Phase 2:** a TUF repository for key rotation and
        rollback protection, once block lists and several lists exist.
- [x] **D5 · Where search results come from.** Decided 2026-12-13.
      - OpenFace's catalog is the index: the only one whose entries come
        with torrents, web seeds and witness signatures. Hugging Face
        metadata can enrich it later.
      - The client downloads the whole catalog dump (about 580 KB in
        December 2026) and searches locally: queries never leave the
        machine, and search works offline.
      - The catalog is untrusted. Tiers come only from checking manifest
        signatures locally; results show `unverified` until checked, and
        the top results are checked on demand. Models with pickle or code
        files are hidden unless asked for.
      - **Design change:** agents may see and request `mirror_attested`
        models, with a person's approval every time. Automatic installs
        (no prompt) still require `publisher_signed`. Reason: no catalog
        model is publisher-signed yet, so the old default would show
        agents nothing.
- [x] **D6 · Daemon ↔ CLI/MCP protocol.** Decided 2026-12-13.
      - gRPC over a Unix socket, the same stack and pinning rules as the
        sidecar. API package `llmnet.daemon.v1`; `install_status`
        streams progress.
      - Socket: in standard mode a private per-user directory
        (`$XDG_RUNTIME_DIR/llmnet/` on Linux, Application Support on
        macOS); in higher-security mode `/run/llmnet/daemon.sock`, with
        allowed users checked from peer credentials.
      - **Every caller is treated as possibly an agent.** The daemon
        can't reliably tell an agent from a person, so it doesn't try:
        anything that matters (an install outside policy, a policy or
        trust change, a removal) needs an approval whoever asks. The
        caller's uid and process name go in the audit log as labels, never
        as authorization. The CLI and MCP behave the same.

## Work streams

### 1. Daemon (`llmnetd`)

Progress (2026-12-13): the core is in `internal/daemon`: persisted install
jobs, an approval gate (10-minute expiry, bound to one job and model ID),
re-verification after a restart and an append-only audit log, with tests.
It accepts only OpenFace manifests signed by its own witness keys, and takes
web seeds and trackers from the signed manifest, not from the caller. The gRPC
API (`proto/llmnet/daemon/v1`, standard-mode socket, peer credentials) and the
`daemon`, `request`, `approve`, `deny`, `jobs` and `status` commands work.
The MCP server's `search_models`, `install_model` and `install_status` use the
same pieces. `cancel`, service files, `llmnet setup` and higher-security mode
followed, then the macOS Authorization Services prompt and the macOS
standard-mode notification and window, per-user limits (stream 1), and the
check of witnessed files against Hugging Face before a person is asked
(stream 8). Still to do: the standard-mode notification on Linux, the polkit
prompt.

First live run (2026-12-13, macOS, Qwen2.5-0.5B from its OpenFace `.torrent`):
request, approve at the terminal, installed in under 10 s, and `path --verify`
passed. The same request by magnet link alone never got the file list, so the
daemon now gives up on a magnet after 3 minutes and `request` warns when there
is no `.torrent`.

Linux (2026-12-13, Ubuntu 24.04 in the LXD sandbox): all tests passed, and the
same model installed through the daemon into an empty store, approved at the
terminal over SSH.

Later the same day, on the code with search, policy and the parser sandbox:

- **Higher-security mode:** a full install on Ubuntu 24.04 (approved as root in
  the container) and on macOS 27 (approved with `sudo`). A non-root user was
  refused, including by a direct API call. This found a `trust.json` that root
  could write unreadable to the daemon, since fixed.
- **Standard-mode services:** the systemd user unit started; the macOS launch
  agent also restarted after a kill. It had no log file, since fixed.
- **MCP:** `search_models`, `install_model` by name and model ID and
  `install_status` against the live catalog.
- **End to end through MCP** (Linux sandbox, after the macOS prompt was
  merged): a scripted MCP client searched, requested Qwen2.5-0.5B, was
  approved on a terminal outside MCP and read the installed path, in standard
  and higher-security mode. In higher security an ordinary user's approval was
  refused and root's accepted. A real coding agent has not yet been tried.

- [ ] Long-running service: job queue for installs, state directory, the
      store, seeding, and the gRPC API (D6). Built: all but seeding.
- [x] Two modes (D1). Built: `llmnet setup` writes a launchd agent or systemd
      user unit; `llmnet setup --system` prints a root script for the
      `llmnet` user, a system service and `sudo llmnet approve`. Tested on
      Ubuntu 24.04 in an LXD container and on macOS 27.
- [x] Migration from standard to higher security, re-verifying every model:
      `llmnet migrate`. Each model needs approval, and its files are copied
      from the old store. Run on Ubuntu 24.04 (2026-12-14), not yet on macOS.
- [x] CLI and MCP server become thin clients of the daemon. `llmnet
      install` without a daemon stays available for tests and scripts.
      Installs, removals and reads of what is installed go through it; with no
      daemon, reads go to the store. Verification and catalog search stay in
      the client.
- [x] Jobs survive restarts: resume downloads from quarantine, re-verify
      before promoting. Done: jobs are persisted, approved ones are verified
      again and resumed, and finished pieces in quarantine are not downloaded
      twice. Tested with a local seeder.
- [x] Audit log: every MCP and CLI call with the caller's name and
      process, appended locally (design rule 7). Rate limits per caller.
      Built: the daemon logs requests, decisions, results and reads (repeats
      within a minute once) with uid, process and client; the MCP server logs
      every tool call with the client's name to `mcp-calls.jsonl`. Limits per
      uid: 3 waiting requests (5 across all users), 20 new ones and 30 Hugging
      Face checks an hour, and 3 approval dialogs per job. Commands typed at the CLI are logged to `cli-calls.jsonl`, with the
      calling process and no arguments; commands run as root aren't, and reach
      the log only through the daemon.
- [ ] Approval prompt per platform (D2). Shows name, tier, signer or
      witness, trust path, upstream commit, size, license, and for
      mirror-attested models what the witness did and did not check. Built: in
      higher-security mode on macOS, `llmnet approve` (no `sudo`) has the
      daemon open the system's authentication dialog, with the model name, tier
      and request code. The other details stay in the terminal. Run
      against the real dialog on macOS 27 (2026-12-13): approving installed
      Qwen2.5-0.5B, and Cancel on a second request left it waiting. SSH
      sessions are untested and fall back to `sudo`. In standard mode on macOS
      the daemon notifies and opens a details window (`osascript`) with
      Approve, Deny and Later, one request at a time; Later is the default, so
      a stray Return approves nothing. Approve and Deny were run for real on
      macOS 27 from a daemon started in a terminal, not yet as a launch agent.
      The notification shows as coming from Script Editor. Linux has no window
      yet. The terminal and window say whether Hugging Face confirmed the
      file hashes, and the macOS authentication dialog says when it did not;
      this wording hasn't been looked at on screen.
- [x] Approvals expire, are bound to one model ID and one job, and are
      logged.
- [ ] Policy file. Built: minimum tier, size limit and license allowlist in
      `~/.config/llmnet/policy.toml` (`/etc/llmnet` in higher security), read
      at request, approval and download. One minimum tier applies to every
      caller, since the daemon can't tell agents from people (D6). No `warn`
      mode or auto-install rules: nothing the daemon installs is
      publisher-signed yet. `allow_unconfirmed_upstream` (default false) lets
      a mirror-attested model be requested when Hugging Face gives no answer.
- [x] `remove_model` also needs approval.

### 3. Trust list

- [ ] Format and signature (D4), with a schema and test vectors. Needs the
      `llmnet-trust` repository and the offline key.
- [ ] A static default list. Built: OpenFace's witness keys and the allowed
      licenses, embedded in the binary. Not yet: fetching a signed, versioned
      update.
- [ ] First contents: upstream labs' keyless identities where they exist.
- [x] `llmnet trust` shows the list, adds or removes witnesses and blocks
      models; agents can't change trust over MCP.

### 4. Search, inspect and fit

- [x] Catalog client (D5): the whole catalog is cached for an hour and
      searched locally; a blocked host is reported.
- [x] `search_models`: words, format, license, size, catalog tag
      (architecture or task), quantization, parameter count and `min_tier`;
      only installable models with a trusted signature unless asked.
      Quantization and parameter count are read from names.
- [x] `inspect_model`: signed fields only, trust path, source health
      (seeders, web seeds), estimated download time. Seeders are the catalog's
      claim, web seeds aren't probed, and the time assumes 100 Mbit/s.
- [x] `check_fit`: local VRAM/RAM/disk against the model's size and
      quantization. An estimate from file sizes: weights plus 20%. GPU memory
      is read from `nvidia-smi` only, and is untested on real GPU hardware.
- [x] Untrusted text. Search returns only fields limited to the characters
      repo names use, and never summaries or tags; fuzzed.

### 5. MCP tools

- [x] `install_model` (returns a job ID; the approval happens outside) and
      `install_status`, as daemon clients. `install_model` takes a model ID or
      name from search, or a manifest path. No `dry_run` yet.
- [x] `search_models`.
- [x] `remove_model`, `inspect_model` and `check_fit`.
- [x] `get_model_path` adds suggested settings for llama.cpp, vLLM and
      Ollama. The suggestions haven't been run against those programs.
- [x] Limit what a tool can reach: paths only in the model store and folders
      named with `llmnet mcp --allow-dir`, and `check_network` only on the
      services llmnet depends on.
- [x] Contract tests: every tool's output schema, no free text, tier on
      every result.
- [x] Prompt-injection test set: hostile model names, descriptions and
      manifests, checked to come out fenced or refused.

### 6. Install pipeline hardening

- [x] Parser sandbox: weight and JSON checks run in a separate process with no
      network or file access, seccomp on Linux, `sandbox-exec` on macOS.
- [x] Full checks: safetensors tensors cover the data exactly and match
      their shapes; GGUF header walked with bounds, and each tensor's size
      fits in the file without overlapping; config and tokenizer files have
      the types runtimes rely on; chat templates must close their tags and
      may not reach for Python internals. The template check is a list of
      known tricks, not a proof, so runtimes should still sandbox templates.
      Five published models passed (2026-12-14), three of them GGUF.
- [x] Go fuzz targets for the weight, manifest, bundle, policy and catalog
      parsers, run briefly in CI.
- [x] Store: files are moved from quarantine, not copied, where the
      filesystem allows, and identical files of 1 MiB or more are hard-linked
      across models after the older copy is re-hashed.

### 7. Transport

- [x] Resume from quarantine after a restart.
- [x] Ban peers and web seeds that send bad pieces; report them. The
      library bans a peer and suspends a web seed; the daemon logs banned peers
      and the count of bad pieces as `bad_source`. Bad web seeds aren't named.
- [ ] Bandwidth and disk limits; seeding opt-in, verified files only,
      trusted and not blocked (design: moderation). Built: the policy's
      `max_download_mb_per_s` and `max_store_gb`, and a free-disk check before
      asking, approving and downloading. Not yet: seeding.
- [x] Prefer `.torrent` over magnet when the catalog has one (Phase 0:
      magnet metadata can stall with one seeder).
- [x] Baseline: compare with a direct Hugging Face download on the same
      model (left over from Phase 0). Measured 2026-12-14 in the Linux
      sandbox, Qwen2.5-0.5B (289.6 MB), three runs each: llmnet 7.5, 6.5 and
      7.5 s from approval to installed, with verification; `curl` of the same
      10 files one after another 5.0, 4.7 and 4.6 s, without it. One small
      model on one fast connection, so no basis for claims about large ones.

### 8. Witness

- [x] The mirror-attested tier needs at least one witness at the MVP.
      Decided 2026-12-14: rely on OpenFace's witnesses, which the client
      already verifies, and run no llmnet witness for the MVP. That avoids
      hosting one and keeping its key. The cost is that the tier depends on
      one outside project. An llmnet witness is left to Phase 2, which needs
      two independent ones.
- [x] Don't rest on the witness alone: check mirror-attested files against
      the signed commit on Hugging Face, so a stolen OpenFace key is not
      enough by itself. Built: see [Resolving the single point of
      trust](design.md#resolving-the-single-point-of-trust). What remains:
      - If OpenFace's catalog or witnesses stop, there are no new
        mirror-attested models to install. The check confirms a signature; it
        can't replace one.
      - With `allow_unconfirmed_upstream = true` and no answer from Hugging
        Face, the witness is trusted alone.
      - A compromised publisher account on Hugging Face passes both checks.
- [x] Run a full daemon install with the upstream check. Done 2026-12-14 in
      the Linux sandbox, standard mode: Qwen2.5-0.5B was requested, shown as
      confirmed by Hugging Face, approved at a terminal and installed. With
      Hugging Face unreachable from the daemon, the request was refused. A
      mismatch has only been unit-tested.

Later, in Phase 2: require two independent operators, not two keys.

### 9. Releases

- [x] Reproducible builds for Linux and macOS (amd64, arm64):
      `scripts/build.sh`, checked in CI on both.
- [ ] Releases signed keyless from GitHub Actions, with an SBOM, and
      verifiable with `llmnet verify` itself. Built: the workflow, which makes
      a draft release from a version tag. It has never run.
- [ ] Packages: Homebrew tap and `.deb`; install script that checks the
      signature. Built: the `.deb`, installed in CI, and `scripts/install.sh`,
      tested with a stand-in for cosign. The tap needs its own repository.
- [x] CI on Linux and macOS runners, plus the existing vet, race tests
      and govulncheck.

### 10. Gate B preparation

- [x] Update the threat model with D1 and D2, the daemon, and the
      findings above: [threat-model.md](threat-model.md).
- [x] Review package: architecture, data flows, trust boundaries, how to
      build and test, known limits, including the upstream check and its
      policy opt-out: [review-package.md](review-package.md).
- [ ] Find and book the reviewer (for example through OpenSSF or OSTIF),
      and agree scope and budget.
- [ ] Fix findings; publish the report with the MVP announcement.

### 11. Docs

- [x] Quickstart for people, and MCP setup snippets for coding agents:
      [quickstart.md](quickstart.md).
- [x] Plain-language explanation of tiers, approvals and what verification
      does not catch (backdoored weights): [trust.md](trust.md).

## Suggested order

1. **Decisions** are all made (D1–D6), and the macOS approval spike (D2)
   passed.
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
      state that limit plainly. `llmnet status`, the approval prompts in the
      terminal and window, `llmnet setup`, the README and the daemon's log
      now do; the higher-security half is unit-tested but has had no outside
      check.
- [ ] Hostile manifests, names and files are fenced, refused, or crash
      only the sandboxed parser, never the daemon.
- [x] Fuzzing runs in CI with no open crashes.
- [ ] Signed, reproducible releases.
- [ ] External review done and its findings fixed or documented.
