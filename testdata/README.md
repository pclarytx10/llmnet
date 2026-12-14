# Test data

## Reference fixture

`internal/oms` has a test that checks a bundle produced by the
[`model_signing`](https://github.com/sigstore/model-transparency) reference
tool. The fixture is committed in `reference/`; the test skips only if it is
missing. To remake it (requires [uv](https://docs.astral.sh/uv/) and OpenSSL):

```bash
cd testdata && mkdir -p reference/model/sub && cd reference
printf 'fake weights\n' > model/model.safetensors
printf '{"a":1}\n' > model/config.json
printf 'tok\n' > model/sub/tokenizer.json
openssl ecparam -name prime256v1 -genkey -noout -out key.priv
openssl ec -in key.priv -pubout -out key.pub
uvx --with certifi --with pyopenssl --from model-signing==1.1.1 \
  model_signing sign key model --private_key key.priv --signature model.sig
rm key.priv
```

Commit `model/`, `model.sig` and `key.pub`, never the private key.

`model-signing` 1.1.1 imports `certifi` and `pyOpenSSL` without declaring
them as dependencies, hence the `--with` flags. It also spells its options
with underscores (`--private_key`, `--public_key`), unlike newer docs.

## sigstore-public-good

A real keyless (Sigstore) OMS bundle, copied from the `v1.1.0-sigstore`
test vectors in
[sigstore/model-transparency](https://github.com/sigstore/model-transparency/tree/main/scripts/tests)
(Apache-2.0). It was signed with model-signing 1.1.0 by
`stefanb@us.ibm.com` through `https://sigstore.verify.ibm.com/oauth2`,
using Sigstore's public-good Fulcio and Rekor. `ignore-me` is not signed
and must be ignored when hashing.

`trusted_root.json` is a snapshot of Sigstore's public-good trusted root,
fetched over TUF on 2026-12-13, so the test runs offline. To refresh it,
run `llmnet verify` with `--identity` and `--issuer` and no
`--trusted-root`, then copy `~/.sigstore/root/*/targets/trusted_root.json`.
