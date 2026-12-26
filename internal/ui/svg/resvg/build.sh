#!/bin/bash
# Builds ../resvg.wasm.gz from this folder and writes its hash down.
#
#   ./build.sh           # build it, after a change here
#   ./build.sh --check   # build it and fail unless it is the one that fazai ships
#
# It needs rustup, which takes the compiler and the target from rust-toolchain.toml. Cargo.lock pins
# every crate by its checksum. The result is the same on every machine and in every folder; the hash
# is of the unpacked program, because gzip's versions pack differently.
set -euo pipefail
cd "$(dirname "$0")"
want=$(sed -n 's/^channel = "\(.*\)"$/\1/p' rust-toolchain.toml)
got=$(rustc --version | cut -d' ' -f2)
if [ "$got" != "$want" ]; then echo "this needs Rust $want through rustup, not $got" >&2; exit 1; fi
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cargo_home=${CARGO_HOME:-$HOME/.cargo}
RUSTFLAGS="-C target-feature=+simd128 --remap-path-prefix=$cargo_home=cargo --remap-path-prefix=$PWD=resvg" \
  cargo build --locked --release --target wasm32-unknown-unknown --target-dir "$work"
cp "$work/wasm32-unknown-unknown/release/fazai_svg.wasm" "$work/resvg.wasm"
for path in "$cargo_home" "$HOME/" "$PWD"; do
  if grep -aqF -- "$path" "$work/resvg.wasm"; then echo "resvg.wasm contains a local path: $path" >&2; exit 1; fi
done
sum=$(cd "$work" && sha256sum resvg.wasm)
echo "$sum"
if [ "${1:-}" = --check ]; then
  if [ "$sum" != "$(cat resvg.wasm.sha256)" ]; then echo "this isn't the program in resvg.wasm.sha256" >&2; exit 1; fi
  gzip -dc ../resvg.wasm.gz | cmp - "$work/resvg.wasm"
  exit
fi
gzip -9n <"$work/resvg.wasm" >../resvg.wasm.gz
echo "$sum" >resvg.wasm.sha256
