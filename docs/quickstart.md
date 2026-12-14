# Quickstart

llmnet installs open-weight models that a person has approved. This takes about five minutes on Linux or macOS. What the tiers and approvals mean is in [trust.md](trust.md).

## 1. Build

There are no releases yet, so build from source with Go 1.27 or later:

```bash
git clone https://github.com/pclarytx10/llmnet
cd llmnet
go build -o llmnet ./cmd/llmnet
```

## 2. Start the daemon

```bash
./llmnet daemon
```

Leave it running and use another terminal. To have it start at login instead, `./llmnet setup` writes a launchd agent or systemd user unit and prints the command that enables it.

## 3. Find a model

```bash
./llmnet search qwen 0.5b instruct
./llmnet search --format gguf --max-gb 3 --license apache-2.0
```

Only models with a trusted signature and safe file formats are shown. `--all` shows the rest.

## 4. Ask for it, then approve it

```bash
./llmnet request mlx-community/Qwen2.5-0.5B-Instruct-4bit
```

This downloads nothing. It prints a job ID and the command that approves it:

```bash
./llmnet approve <job-id>
```

Read what it shows before you answer: the name, who signed it, the upstream commit, the license and the size. A request expires after 10 minutes. On macOS the daemon also opens a window with Approve, Deny and Later.

Follow the download:

```bash
./llmnet status --wait <job-id>
```

## 5. Use it

```bash
./llmnet list
./llmnet path --verify <model-id>
```

`path` prints the model's read-only directory. Point llama.cpp, vLLM, Ollama or your own code at it. To delete a model, `./llmnet remove <model-id>`, which also waits for approval.

## Connect a coding agent

The agent gets llmnet's tools over MCP. It can search, inspect, check fit and ask for installs; it can't approve them.

Claude Code:

```bash
claude mcp add llmnet -- /absolute/path/to/llmnet mcp
```

Other clients that read an `mcpServers` block:

```json
{
  "mcpServers": {
    "llmnet": { "command": "/absolute/path/to/llmnet", "args": ["mcp"] }
  }
}
```

Tools that take a path read only the model store. To let them check files elsewhere, add `"--allow-dir", "/path/to/folder"` to the arguments.

Then ask the agent for something like "find a small instruction-tuned model that fits on this machine and install it". It should stop and tell you to approve.

## Limits you can set

`~/.config/llmnet/policy.toml`:

```toml
max_size_gb = 40             # largest model
max_store_gb = 200           # all models together
max_download_mb_per_s = 20
licenses = ["apache-2.0", "mit"]
```

`./llmnet trust` shows what is in force, and `./llmnet trust block <model-id>` refuses a model.

## Stronger approval

In this setup an agent that can run programs as you could approve its own request. If your agent has a shell, use [higher-security mode](../README.md#moving-to-higher-security): `llmnet setup --system`.
