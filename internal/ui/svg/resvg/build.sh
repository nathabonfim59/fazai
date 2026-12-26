#!/bin/bash
# Builds ../resvg.wasm.gz from this folder. It needs Rust with the wasm32-unknown-unknown target;
# Cargo.lock pins every crate by its checksum.
set -euo pipefail
cd "$(dirname "$0")"
target=$(mktemp -d)
trap 'rm -rf "$target"' EXIT
RUSTFLAGS="-C target-feature=+simd128 --remap-path-prefix=$HOME=/" cargo build --locked --release --target wasm32-unknown-unknown --target-dir "$target"
gzip -9n <"$target/wasm32-unknown-unknown/release/fazai_svg.wasm" >../resvg.wasm.gz
ls -l ../resvg.wasm.gz
