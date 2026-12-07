#!/usr/bin/env bash
set -euo pipefail

if [ -z "${ARTIFACTS_DIR:-}" ]; then
  echo "error: ARTIFACTS_DIR must be set" >&2
  exit 1
fi
if [ -z "${RELEASE_TAG:-}" ]; then
  echo "error: RELEASE_TAG must be set" >&2
  exit 1
fi
if [ -z "${KURA_RELEASE_SIGNING_KEY:-}" ]; then
  echo "error: KURA_RELEASE_SIGNING_KEY must be configured" >&2
  exit 1
fi
if [ -z "${KURA_RELEASE_PUBLIC_KEY:-}" ]; then
  echo "error: KURA_RELEASE_PUBLIC_KEY must be configured" >&2
  exit 1
fi
if [ -z "${EXPECT_BINARIES:-}" ]; then
  echo "error: EXPECT_BINARIES must be set" >&2
  exit 1
fi

shopt -s nullglob
archives=()
for path in "${ARTIFACTS_DIR}"/*.tar.gz "${ARTIFACTS_DIR}"/*.zip; do
  archives+=("$(basename "${path}")")
done
if [ "${#archives[@]}" -eq 0 ]; then
  echo "error: no release archives (*.tar.gz, *.zip) found in ${ARTIFACTS_DIR}" >&2
  exit 1
fi

(cd "${ARTIFACTS_DIR}" && sha256sum -- "${archives[@]}" > SHA256SUMS)

go run ./cmd/kura-sign sign \
  -in "${ARTIFACTS_DIR}/SHA256SUMS" \
  -out "${ARTIFACTS_DIR}/SHA256SUMS.mldsa87.sig" \
  -context "kura-release:${RELEASE_TAG}:tai-kun/kura"

go run ./cmd/kura-sign verify \
  -in "${ARTIFACTS_DIR}/SHA256SUMS" \
  -sig "${ARTIFACTS_DIR}/SHA256SUMS.mldsa87.sig" \
  -version "${RELEASE_TAG}" \
  -repo "tai-kun/kura"

(cd "${ARTIFACTS_DIR}" && sha256sum -c SHA256SUMS)

VERIFY_DIR="$(mktemp -d)"
trap 'rm -rf "${VERIFY_DIR}"' EXIT

for archive in "${archives[@]}"; do
  archive_path="${ARTIFACTS_DIR}/${archive}"
  case "${archive}" in
    *.tar.gz)
      tar -xzf "${archive_path}" -C "${VERIFY_DIR}"
      ;;
    *.zip)
      if command -v unzip >/dev/null 2>&1; then
        unzip -q "${archive_path}" -d "${VERIFY_DIR}"
      else
        powershell.exe -NoProfile -Command "Expand-Archive -Path '${archive_path}' -DestinationPath '${VERIFY_DIR}' -Force"
      fi
      ;;
  esac
done

read -r -a expected_bins <<< "${EXPECT_BINARIES}"
for bin in "${expected_bins[@]}"; do
  bin_path="${VERIFY_DIR}/${bin}"
  if [ ! -f "${bin_path}" ]; then
    echo "error: expected binary ${bin} not found after extracting archives" >&2
    exit 1
  fi
  BUILD_INFO="$(go version -m "${bin_path}")"
  if ! grep -Fq -- "-X main.version=${RELEASE_TAG}" <<< "${BUILD_INFO}"; then
    echo "error: signed archive ${bin} missing main.version=${RELEASE_TAG}" >&2
    exit 1
  fi
  if ! grep -Fq -- "-X main.releasePublicKey=mldsa87:" <<< "${BUILD_INFO}"; then
    echo "error: signed archive ${bin} missing ML-DSA-87 release public key" >&2
    exit 1
  fi
done
