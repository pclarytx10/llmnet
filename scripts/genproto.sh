#!/bin/sh
# Regenerates internal/daemonpb. Needs protoc (brew install protobuf) and:
#   go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
#   go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
set -eu
cd "$(dirname "$0")/.."
PATH="$(go env GOPATH)/bin:$PATH"
module=github.com/pclarytx10/llmnet
protoc -I proto \
	--go_out=. --go_opt=module=$module \
	--go-grpc_out=. --go-grpc_opt=module=$module \
	llmnet/daemon/v1/daemon.proto
