package hub

// GitCloneHelper is installed as /usr/local/bin/vmgen-clone in every machine. "vmgen-clone URL [DIR]" keeps one
// bare mirror per URL in the cache folder shared by all spaces ($VMGEN_GIT_CACHE, default
// /var/cache/vmgen/git), updates it, and clones from it with --reference --dissociate: only what is new
// crosses the network, and the clone does not depend on the mirror afterwards (the cache may be pruned).
const GitCloneHelper = `#!/usr/bin/env bash
set -euo pipefail
URL=${1:?usage: vmgen-clone URL [DIR]}
DIR=${2:-$(basename "${URL%.git}")}
CACHE=${VMGEN_GIT_CACHE:-/var/cache/vmgen/git}
case "$URL" in -*) echo "vmgen-clone: the URL must not start with a dash" >&2; exit 2 ;; esac
[ ! -e "$DIR" ] || { echo "vmgen-clone: $DIR already exists" >&2; exit 1; }
mkdir -p "$CACHE"
KEY=$(printf '%s' "$URL" | sha256sum | cut -c1-16)
MIRROR="$CACHE/$KEY.git"
(
  flock 9
  if [ -d "$MIRROR" ]; then
    git -C "$MIRROR" remote update --prune >/dev/null 2>&1 || echo "vmgen-clone: could not update the mirror; using what it has" >&2
  else
    rm -rf "$MIRROR.tmp"
    if git clone -q --mirror -- "$URL" "$MIRROR.tmp"; then mv "$MIRROR.tmp" "$MIRROR"; else rm -rf "$MIRROR.tmp"; fi
  fi
) 9>"$CACHE/$KEY.lock" || true
if [ -d "$MIRROR" ]; then
  git clone --reference "$MIRROR" --dissociate -- "$URL" "$DIR"
else
  git clone -- "$URL" "$DIR"
fi
`
