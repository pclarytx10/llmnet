# Third-party notices

## Libraries in the binary

The licenses and notices of everything linked into llmnet are in
[THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt), which
`scripts/licenses.sh` makes. It ships with each release. Some are under the
Mozilla Public License 2.0, including the BitTorrent library,
[anacrolix/torrent](https://github.com/anacrolix/torrent); their source is at
the versions listed there.

## OpenFace

`internal/openface` mirrors the manifest structure and pinned witness keys of
[openface-ai/openface](https://github.com/openface-ai/openface), so that
OpenFace signatures can be verified. OpenFace is distributed under this
license:

```
MIT License

Copyright (c) 2026 OpenFace Contributors (openface.co)

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## sigstore/model-transparency test vectors

`testdata/sigstore-public-good/` contains a signed test model and its
keyless signature bundle from
[sigstore/model-transparency](https://github.com/sigstore/model-transparency),
Copyright The Sigstore Authors, licensed under the Apache License,
Version 2.0. `trusted_root.json` is Sigstore's public-good trusted root,
published by the Sigstore project.
