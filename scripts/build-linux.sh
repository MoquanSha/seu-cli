#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
version=$(node -p "require('./package.json').version")
mkdir -p dist
stage=$(mktemp -d dist/.linux-build.XXXXXX)
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM

for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build \
        -mod=readonly -trimpath -buildvcs=false \
        -ldflags "-s -w -X github.com/xiaoan17/seu-cli/internal/cli.Version=$version" \
        -o "$stage/seu-cli-linux-$arch" ./cmd/seu-cli
done

cp internal/networkportal/LICENSE "$stage/THIRD_PARTY_NOTICES.txt"
(
    cd "$stage"
    sha256sum seu-cli-linux-amd64 seu-cli-linux-arm64 THIRD_PARTY_NOTICES.txt > SHA256SUMS
)
mv "$stage/seu-cli-linux-amd64" "$stage/seu-cli-linux-arm64" "$stage/THIRD_PARTY_NOTICES.txt" "$stage/SHA256SUMS" dist/
