#!/usr/bin/env bash
# Records docs/demo.gif and docs/demo.mp4 with the vmgen on PATH and a real machine for ~/vmgen-demo/shop, removed
# afterwards. Needs vhs: nix shell nixpkgs#vhs --command docs/demo.sh
set -euo pipefail
cd "$(dirname "$0")"
D=~/vmgen-demo P=~/vmgen-demo/shop
[ ! -e "$D" ] || { echo "$D exists already"; exit 1; }
if vmgen ls --json | grep -q '"name": "shop"'; then echo "there is a machine named shop already"; exit 1; fi
clean() { vmgen rm -y shop >/dev/null 2>&1 || true; rm -f "$P"/{package.json,package-lock.json,server.js,vmgen.yaml,vmgen.lock}; rmdir "$P" "$D"; }
mkdir -p "$P"; trap clean EXIT
echo '{ "name": "shop", "private": true, "engines": { "node": "22" }, "scripts": { "dev": "node server.js" } }' > "$P/package.json"
echo 'require("http").createServer((q, r) => r.end("hello from " + require("os").hostname() + "\n")).listen(3000)' > "$P/server.js"
vhs demo.tape
