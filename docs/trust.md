# What llmnet checks, and what it can't

## Tiers

Every model carries one of these. Ask "who says these are the right files?"

| Tier | Who says so | What it means | What it doesn't mean |
| --- | --- | --- | --- |
| **publisher_signed** | The people who made the model signed the file list | These are the files the publisher released | That the model is good or safe |
| **mirror_attested** | A witness on your trust list signed that the files match a commit on Hugging Face | They matched that commit when the witness looked. Before asking you to approve, the daemon also asks Hugging Face | That the publisher signed anything. A taken-over publisher account is copied faithfully |
| **unverified** | Nobody | Only that the files hash to a certain ID | Anything about where they came from |

Today the daemon installs from OpenFace's catalog, so what it installs is mirror_attested. A publisher's OpenSSF signature can be checked and installed with `llmnet verify` and `llmnet install`.

## Approvals

Nothing is downloaded or deleted until a person approves that one job, which names one model. What stands between an agent and that approval depends on the mode (`llmnet status` says which you're in):

| Mode | How you approve | Stops | Doesn't stop |
| --- | --- | --- | --- |
| Standard | `llmnet approve`, or the window on macOS | An agent limited to llmnet's tools | An agent that can run programs as you. It can approve for itself, or edit the policy and the store |
| Higher security | `sudo llmnet approve`, or the system's password dialog on macOS | An agent with a shell running as you | Anything with root. Also, if `sudo` doesn't ask you for a password, neither does it ask the agent |

## What is checked on every install

- The signature, against witness keys on your machine.
- With Hugging Face, that the signed hashes are the ones in that commit.
- Every file's SHA-256, after download and before it enters the store.
- That there is no pickle, Python or native code.
- The structure of safetensors, GGUF and config files, in a process with no network or file access.
- That chat templates don't use the known ways of escaping into Python.
- Your policy: size, license, tier and block list.

## What none of this catches

- **Backdoored or badly behaved weights.** A model can be trained to misbehave on a hidden trigger, and its files are perfectly well formed and correctly signed. Choose publishers you trust, and test what you run.
- **A runtime that runs what a model says.** llmnet refuses code files and known template tricks, but it doesn't control llama.cpp, vLLM or your own loader. Don't turn on `trust_remote_code`.
- **A compromised publisher.** If someone takes over a publisher's account and uploads new files, the signature and the upstream check both pass.
- **Being watched.** Peers, trackers and web seeds see your address, and Hugging Face sees which model you asked about.
