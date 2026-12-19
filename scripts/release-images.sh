#!/usr/bin/env bash
set -euo pipefail

tag=${1:-}
if [[ ! $tag =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    printf 'Usage: bash scripts/release-images.sh vMAJOR.MINOR.PATCH\n' >&2
    exit 2
fi

cd "$(dirname "${BASH_SOURCE[0]}")/.."
mkdir -p dist

name="angedelamort/soulseekarr"
versioned_image="${name}:${tag}"
latest_image="${name}:latest"
archives=()

for arch in amd64 arm64; do
    platform="linux/$arch"
    docker buildx build --platform "$platform" --load \
        --provenance=false --sbom=false \
        --build-arg "VERSION=$tag" --tag "$versioned_image" .

    actual_platform=$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$versioned_image")
    if [[ $actual_platform != "$platform" ]]; then
        printf 'Expected %s image, got %s\n' "$platform" "$actual_platform" >&2
        exit 1
    fi

    actual_version=$(docker run --rm --network none --platform "$platform" "$versioned_image" --version)
    if [[ $actual_version != "$tag" ]]; then
        printf 'Expected binary version %s, got %s\n' "$tag" "$actual_version" >&2
        exit 1
    fi

    docker image tag "$versioned_image" "$latest_image"
    for image in "$versioned_image" "$latest_image"; do
        archive="soulseekarr-$arch-${image##*:}.tar.gz"
        docker image save "$image" | gzip -n > "dist/$archive"
        tar -xOzf "dist/$archive" manifest.json |
            jq -e --arg image "$image" 'length == 1 and .[0].RepoTags == [$image]' >/dev/null
        archives+=("$archive")
    done
done

(
    cd dist
    sha256sum "${archives[@]}" > SHA256SUMS
)
