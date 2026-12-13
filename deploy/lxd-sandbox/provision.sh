#!/usr/bin/env bash
# Runs inside the sandbox as root: installs Go, uv and git, creates an
# unprivileged "tester" user, and builds llmnet from GitHub.
set -euo pipefail
REPO=${REPO:-https://github.com/pclarytx10/llmnet.git}
GO_VERSION=${GO_VERSION:-}

export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -y -q --no-install-recommends ca-certificates curl git build-essential jq openssl python3

if [ -z "$GO_VERSION" ]; then
  GO_VERSION=$(curl -fsSL 'https://go.dev/dl/?mode=json' | jq -r '.[0].version')
fi
if ! /usr/local/go/bin/go version 2>/dev/null | grep -q "$GO_VERSION "; then
  file="$GO_VERSION.linux-amd64.tar.gz"
  sum=$(curl -fsSL 'https://go.dev/dl/?mode=json&include=all' |
    jq -r --arg f "$file" '.[].files[] | select(.filename==$f) | .sha256')
  [ -n "$sum" ] || { echo "no checksum for $file"; exit 1; }
  curl -fsSL -o "/tmp/$file" "https://go.dev/dl/$file"
  echo "$sum  /tmp/$file" | sha256sum -c -
  rm -rf /usr/local/go && tar -C /usr/local -xzf "/tmp/$file" && rm "/tmp/$file"
fi
ln -sf /usr/local/go/bin/go /usr/local/bin/go
ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt

id tester >/dev/null 2>&1 || useradd -m -s /bin/bash tester
su - tester -c 'command -v uv >/dev/null || curl -LsSf https://astral.sh/uv/install.sh | sh'

# Prefer a git bundle pushed in by setup-host.sh: the sandbox then needs no
# GitHub credentials, and private repos work.
if [ -f /root/llmnet.bundle ]; then
  install -o tester -g tester -m 0644 /root/llmnet.bundle /home/tester/llmnet.bundle
  REPO=/home/tester/llmnet.bundle
fi
su - tester -c "
  set -e
  [ -d llmnet ] || git clone -q $REPO llmnet
  cd llmnet && git pull -q --ff-only $REPO HEAD
  mkdir -p ~/bin && go build -o ~/bin/llmnet ./cmd/llmnet
  go test ./...
  ~/bin/llmnet version
"
echo "provisioned: $(go version)"
