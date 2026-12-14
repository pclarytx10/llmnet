# Threat model for the MVP

This updates the [design's threat model](design.md#threat-model) for what Phase 1 built: a daemon, two security modes and approval outside the agent. It is a draft for the outside review, not a reviewed result.

## Actors

| Actor | Can | Wants |
| --- | --- | --- |
| Coding agent limited to llmnet's MCP tools, possibly steered by prompt injection | Call any tool with any arguments | Install or delete without a person, read files it shouldn't, leak data, read attacker text |
| Agent or malware with a shell as the user | Everything the user can, without root | Approve its own request, swap files, edit policy |
| Another local user (higher-security mode) | Connect to the daemon's socket | Approve, cancel others' jobs, exhaust the daemon |
| Malicious publisher | Publish any files and names upstream | Code execution, parser bugs, text that steers an agent |
| Malicious or taken-over catalog | Serve any catalog, manifests and `.torrent` files | Get a different file installed |
| Holder of a stolen witness key | Sign any manifest | Same |
| Malicious peer or web seed | Serve any bytes | Corrupt or stall a download |
| Network observer or filter | Watch, block, intercept | Learn or block what is downloaded |

## Trust boundaries

1. **Agent ↔ MCP server** (stdio). Everything from the agent is untrusted. Outputs must not carry attacker text.
2. **Client ↔ daemon** (gRPC on a Unix socket). The kernel's peer uid is trusted; process and client names are labels.
3. **Standard vs higher security.** In standard mode the daemon runs as the user, so this boundary does not exist against a shell. In higher security it is the OS user boundary.
4. **Daemon ↔ parser child.** Weight and config files are parsed in a child without network or file access.
5. **Daemon ↔ network.** Catalog, peers, web seeds and Hugging Face are untrusted for content. Hugging Face is trusted to say what a commit holds.

## Threats and answers

| Threat | Answer | What is left |
| --- | --- | --- |
| Agent installs or deletes by itself | No approve or trust tool; approval is bound to one job and model ID and expires in 10 minutes | Standard mode: a shell can approve |
| Agent approves through the dialog | Higher security needs root, or the macOS authorization dialog, asked every time | Passwordless sudo defeats it; `setup` warns |
| Request floods, approval fatigue | 5 waiting (3 per uid), 20 new and 30 upstream checks per uid per hour, 3 dialogs per job, one dialog at a time | No limit on connections or on 33 MB messages to the system socket |
| Attacker text reaches the agent | Fixed fields; names limited to repo-name characters; unusual file names replaced; errors fenced; block page text dropped | A plainly written name can still carry words |
| Tool reads arbitrary files or probes hosts | Paths only in the store and `--allow-dir`; `check_network` only on known hosts | |
| Catalog substitutes files | Witness signature over the file list; every file hashed after download and again in staging | |
| Stolen witness key | Hashes must match the commit on Hugging Face | With `allow_unconfirmed_upstream` and no answer, the witness is trusted alone; no transparency log |
| Taken-over publisher account | None | Passes both checks |
| Code in model files | Only safetensors, GGUF, plain config and a few media types; pickle and code refused | Runtimes' own bugs; `trust_remote_code` set by the user |
| Parser exploits | Bounds checks, fuzzing, confined child process | The confinement is a deny list on both systems |
| Chat template injection | Tags must close; dunder names and `attr` refused | A deny list; new tricks would pass |
| Files changed after install | Read-only files, separate owner in higher security; re-hashed before a path is returned by MCP | Standard mode: the user can change them after the check |
| Uploaded files in migration | Only for an approved local job, from its requester, signed names and sizes, hashed before install | |
| Bad pieces | Piece hashes, bans, final file hashes | A thin swarm can stall |
| Disk exhaustion | Policy limits on model and store size, free-space check | Free space is checked, not reserved |
| Backdoored weights | None | Not detectable here |
| Privacy | Catalog is searched locally | Peers, trackers, web seeds and Hugging Face see the address and model |
