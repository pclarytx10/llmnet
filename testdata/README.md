# Test data

## Reference fixture

`internal/oms` has a test that checks a bundle produced by the
[`model_signing`](https://github.com/sigstore/model-transparency) reference
tool. It is skipped until this fixture exists. To create it (requires
[uv](https://docs.astral.sh/uv/) and OpenSSL):

```bash
cd testdata && mkdir -p reference/model/sub && cd reference
printf 'fake weights\n' > model/model.safetensors
printf '{"a":1}\n' > model/config.json
printf 'tok\n' > model/sub/tokenizer.json
openssl ecparam -name prime256v1 -genkey -noout -out key.priv
openssl ec -in key.priv -pubout -out key.pub
uvx --from model-signing model_signing sign key model --private-key key.priv --signature model.sig
rm key.priv
```

Commit `model/`, `model.sig` and `key.pub`, never the private key.
