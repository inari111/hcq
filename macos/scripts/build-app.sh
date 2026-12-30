#!/bin/sh
# macos/build/hcq.app を組み立てる。--install で ~/Applications/hcq.app に置き換える。
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

swift build -c release --arch arm64
bin=$(swift build -c release --arch arm64 --show-bin-path)

app="$root/build/hcq.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
cp "$bin/HcqApp" "$app/Contents/MacOS/HcqApp"
cp "$root/Resources/Info.plist" "$app/Contents/Info.plist"

codesign --sign - --force "$app"
codesign --verify "$app"
echo "built: $app"

if [ "${1:-}" = "--install" ]; then
    mkdir -p "$HOME/Applications"
    rm -rf "$HOME/Applications/hcq.app"
    cp -R "$app" "$HOME/Applications/hcq.app"
    echo "installed: $HOME/Applications/hcq.app"
fi
