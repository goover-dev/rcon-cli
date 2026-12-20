#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-}"
if [ -z "${VERSION}" ]; then
    echo "VERSION is not set. Use ./compile.sh 0.11.0" >&2
    exit 1
fi

RELEASE_DIR=".tmp/release"

rm -rf "${RELEASE_DIR}"
mkdir -p "${RELEASE_DIR}"
: > "${RELEASE_DIR}/SHA256SUMS"

make_release() {
    local arch="$1"
    local os="$2"
    local release_name="$3"
    local ext="${4:-}"

    local dir="${RELEASE_DIR}/${release_name}"
    mkdir -p "${dir}"

    CGO_ENABLED=0 GOARCH="${arch}" GOOS="${os}" \
        go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" \
        -o "${dir}/rcon${ext}" ./cmd/gorcon

    cp LICENSE README.md CHANGELOG.md rcon.yaml "${dir}/"

    (
        cd "${RELEASE_DIR}"
        case "${os}" in
            linux | darwin | freebsd)
                tar -zcf "${release_name}.tar.gz" "${release_name}"
                sha256sum "${release_name}.tar.gz" >> SHA256SUMS
                ;;
            windows)
                zip -qr "${release_name}.zip" "${release_name}"
                sha256sum "${release_name}.zip" >> SHA256SUMS
                ;;
        esac
        rm -rf "${release_name}"
    )
}

make_release 386   linux   "rcon-${VERSION}-i386_linux"
make_release amd64 linux   "rcon-${VERSION}-amd64_linux"
make_release arm64 linux   "rcon-${VERSION}-arm64_linux"
make_release amd64 freebsd "rcon-${VERSION}-amd64_freebsd"
make_release 386   windows "rcon-${VERSION}-win32" .exe
make_release amd64 windows "rcon-${VERSION}-win64" .exe
make_release amd64 darwin  "rcon-${VERSION}-amd64_darwin"
make_release arm64 darwin  "rcon-${VERSION}-arm64_darwin"
