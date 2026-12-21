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

check_unsafe_entry() {
  local archive_name="$1"
  local entry
  while IFS= read -r entry; do
    case "${entry}" in
      /*|..|../*|*/..|*/../*)
        echo "error: unsafe archive entry '${entry}' in ${archive_name}" >&2
        exit 1
        ;;
    esac
  done
}

for archive in "${archives[@]}"; do
  archive_path="${ARTIFACTS_DIR}/${archive}"
  case "${archive}" in
    *.tar.gz)
      tar -tzf "${archive_path}" | check_unsafe_entry "${archive}"
      tar -xzf "${archive_path}" -C "${VERIFY_DIR}"
      ;;
    *.zip)
      if command -v unzip >/dev/null 2>&1; then
        unzip -Z1 "${archive_path}" | check_unsafe_entry "${archive}"
        unzip -q "${archive_path}" -d "${VERIFY_DIR}"
      else
        win_archive_path="${archive_path}"
        win_verify_dir="${VERIFY_DIR}"
        if command -v cygpath >/dev/null 2>&1; then
          win_archive_path="$(cygpath -w "${archive_path}")"
          win_verify_dir="$(cygpath -w "${VERIFY_DIR}")"
        fi
        # PowerShell reads $env:... directly; single quotes prevent bash expansion.
        # shellcheck disable=SC2016
        PS_ARCHIVE_PATH="${win_archive_path}" PS_DEST_DIR="${win_verify_dir}" \
          powershell.exe -NoProfile -Command 'Expand-Archive -LiteralPath $env:PS_ARCHIVE_PATH -DestinationPath $env:PS_DEST_DIR -Force'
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
