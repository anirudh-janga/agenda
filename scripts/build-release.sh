#!/bin/sh
# Builds the files of a release into dist/: one archive per platform, and their
# checksums. The version comes from the git tag, through Go's build info.
set -eu
cd "$(dirname "$0")/.."
rm -rf dist
mkdir dist
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
	os=${target%/*} arch=${target#*/}
	dir=dist/$os-$arch
	mkdir "$dir"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags='-s -w' -o "$dir/agenda" .
	cp LICENSE README.md "$dir"
	tar -czf "dist/agenda_${os}_$arch.tar.gz" -C "$dir" agenda LICENSE README.md
	rm -r "$dir"
done
cd dist
sha256sum ./*.tar.gz | sed 's|\./||' > checksums.txt
