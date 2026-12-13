#!/usr/bin/env bash
# Gate A demo: a publisher-signed (OMS) model installed from an OpenFace
# swarm, end to end.
#
# No lab publishes OMS signatures for a model in OpenFace's catalog yet, so
# this plays the publisher with a throwaway DEMO key: it signs the exact
# files of an OpenFace torrent with the official model_signing tool. The
# client then downloads those files fresh from the OpenFace swarm and
# installs them as publisher-signed. Everything else is real: the swarm,
# the files, the signature format and the install pipeline.
#
# Second part: installs the same files as mirror-attested (OpenFace witness)
# in another store, then adds the publisher signature, which upgrades the
# model in place with no new download.
#
# Run inside the sandbox as the tester user:
#   scripts/gate-a-demo.sh model.torrent manifest.json
set -euo pipefail
TORRENT=$(realpath "$1")
MANIFEST=$(realpath "$2")
LLMNET=${LLMNET:-$HOME/bin/llmnet}
WORK=${WORK:-$HOME/gate-a}
UVX_FLAGS=(--quiet --with certifi --with pyopenssl --from model-signing==1.1.1)

step() { printf '\n== %s\n' "$*"; }
quiet_fetch() { # quiet_fetch <quarantine> : prints the downloaded directory
  "$LLMNET" fetch --quarantine "$1" --timeout 20m "$TORRENT" 2>"$1.log" | jq -r .Dir
}

rm -rf "$WORK" && mkdir -p "$WORK"/{publisher,client}
chmod 700 "$WORK/publisher"

step "Publisher: get the release files and sign them with a DEMO key"
release=$(quiet_fetch "$WORK/publisher/release")
openssl ecparam -name prime256v1 -genkey -noout -out "$WORK/publisher/demo-publisher.priv" 2>/dev/null
openssl ec -in "$WORK/publisher/demo-publisher.priv" -pubout -out "$WORK/demo-publisher.pub" 2>/dev/null
uvx "${UVX_FLAGS[@]}" model_signing sign key "$release" \
  --private_key "$WORK/publisher/demo-publisher.priv" --signature "$WORK/model.sig"
rm -rf "$WORK/publisher"   # the private key and the publisher's copy are gone
echo "published: model.sig + demo-publisher.pub"

step "Client: download fresh from the OpenFace swarm into quarantine"
export LLMNET_STORE="$WORK/client/store"
q=$(quiet_fetch "$WORK/client/quarantine")
echo "downloaded: $(du -sh "$q" | cut -f1)"

step "Client: verify the OMS signature against the download"
"$LLMNET" verify --bundle "$WORK/model.sig" --key "$WORK/demo-publisher.pub" "$q" | jq -c '{verified, tier, model_id}'

step "Client: install (publisher-signed)"
"$LLMNET" install --bundle "$WORK/model.sig" --key "$WORK/demo-publisher.pub" --yes "$q"
id=$("$LLMNET" list | jq -r '.[0].model_id')
"$LLMNET" path --verify "$id"

step "Upgrade: same files installed as mirror-attested, then publisher-signed"
export LLMNET_STORE="$WORK/client/store2"
q2=$(quiet_fetch "$WORK/client/quarantine2")
"$LLMNET" install --openface-manifest "$MANIFEST" --yes "$q2" | jq -c .
"$LLMNET" attest --bundle "$WORK/model.sig" --key "$WORK/demo-publisher.pub" | jq -c '{tier, signatures: [.signatures[] | {tier, signer}]}'

step "Done"
echo "Gate A: publisher-signed model installed from the OpenFace swarm: $id"
