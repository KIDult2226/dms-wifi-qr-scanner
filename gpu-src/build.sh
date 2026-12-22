#!/bin/sh
set -eu

src_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$src_dir"

qsb="${QSB:-/usr/lib/qt6/bin/qsb}"
if [ ! -x "$qsb" ]; then
  qsb=$(command -v qsb)
fi

for shader in camera.vert camera.frag camera_bgra.frag; do
  "$qsb" --glsl "100 es,120,150,300 es,330" \
    -o "shaders/${shader}.qsb" "shaders/${shader}"
done

build_dir=$(mktemp -d)
trap 'rm -rf "$build_dir"' EXIT
(
  cd "$build_dir"
  qmake6 "$src_dir/wifigpu.pro"
  make -j"$(nproc)"
)

case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

out_dir="$src_dir/../gpu-$arch"
mkdir -p "$out_dir"
cp "$build_dir/libwifigpu.so" "$out_dir/libwifigpu.so"
cp "$src_dir/qmldir" "$out_dir/qmldir"
cp "$src_dir/GpuPreview.qml" "$out_dir/GpuPreview.qml"
ls -la "$out_dir"
