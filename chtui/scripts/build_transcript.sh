#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
clubdeck=${1:-/Applications/Clubdeck.app}
sdk="$clubdeck/Contents/Resources/app.asar.unpacked/node_modules/agora-electron-sdk"
clang++ -std=c++17 -O2 -Wall -Wextra -Werror -dynamiclib -arch arm64 -arch x86_64 \
    -mmacosx-version-min=11.0 -I "$sdk/agora_node_ext/AVPlugin" \
    native/transcript.cpp -o native/transcript.dylib
codesign --force --sign - native/transcript.dylib
