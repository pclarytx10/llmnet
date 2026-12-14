# The model registry: a signed list of approved models

A registry is your organization's list of the exact models its machines may use. It is one signed file. llmnet enforces it: a model that isn't on the list can't be installed, and one that is taken off the list is no longer handed out.

It is not a server. You keep the list, sign it, and share the signed file however you already share configuration.

## The two decisions it keeps apart

A witness or publisher signature says **where files came from**. The registry says **that you allow them**. A model needs both: being on the list doesn't skip signature, format, license, size or tier checks.

Entries name a model ID, which is a hash of the exact files, so approving one build of a model approves nothing else under the same name.

## Keeping the list

On the machine of whoever approves models:

```bash
llmnet registry keygen acme          # writes acme.key (private) and acme.pub
llmnet registry add --by "J. Doe" --note "code review assistant" mlx-community/Qwen2.5-0.5B-Instruct-4bit
llmnet registry sign --key acme.key  # writes registry.json
```

`add` and `remove` edit `approved-models.json`, a plain file that belongs in version control, so a pull request can be the review. `sign` reads it, raises its version and writes `registry.json`. `add --until 2027-06-30` ends one approval on a date. The whole list expires too, 90 days after signing unless `--days` says otherwise, so sign it again before then.

Anyone holding `acme.key` can approve any model. It isn't encrypted: keep it off the machines that install models, and out of version control.

## Turning it on

On each machine, with `sudo` and the installed binary in higher-security mode:

```bash
llmnet registry use --key acme.pub registry.json
```

That copies the public key and the list into llmnet's config folder. Later updates need only `llmnet registry use registry.json`, and an older version is refused. `llmnet registry show` prints what is in force and any installed model it doesn't allow. `llmnet registry off` turns it off.

The daemon reads the files on every request, so no restart is needed.

## What is enforced

| When | What happens to a model that isn't approved |
| --- | --- |
| Search | Hidden unless all models are asked for; never marked installable |
| Request and approval | Refused, and the refusal is logged |
| Before the store | Checked again after download |
| `get_model_path` and `llmnet path` | Refused. The files stay on disk; remove them with `llmnet remove` |
| `llmnet install` | Refused |

A list that is missing, expired, damaged or signed by another key allows nothing: llmnet refuses rather than falling back to no registry.

The block list applies to lookups too, with or without a registry.

## Limits

- **It governs llmnet only.** `ollama pull` or `huggingface-cli` go around it. Use endpoint or network controls for those.
- **Standard mode doesn't protect the files.** A program running as you can turn the registry off or edit the store. For enforcement against users' own agents, use higher-security mode.
- **A path already handed out keeps working.** Removing approval stops new lookups; it doesn't stop a runtime that has the files open.
- **Rollback is checked by `registry use`.** Something that writes the config folder directly can put an older, unexpired list back.
- **Catalog models only.** The daemon installs from OpenFace's catalog. A model signed by your own organization can be approved and installed with `llmnet install`; a daemon path for those is later work.

## Format

`registry.json` is a Sigstore bundle holding a DSSE envelope around an in-toto statement, the same layers as a model signature, with predicate type `https://github.com/pclarytx10/llmnet/approved-models/v1`. The type stops a list passing as a model signature or the other way round. Keys are Ed25519, or ECDSA P-256, P-384 or P-521. Unknown fields are refused.

This isn't the project-wide trust list in [the design](design.md#trust-lists), which names publishers and witnesses and is still to be built.
