#!/usr/bin/env bash
# The workload capabilities end to end, on one Linux host with a kuberoot
# router running (router.sh up) and the uncontained core with a machine and
# the container module's processes, not yet registered (stand.sh fetch pki
# core module regfile):
#
#   setup    a signed repository on http://<host>:8765 with podinfo (a chart
#            with a Deployment) and hello-wasm (a Program that requires
#            workload:wasm), the kubepkg CRDs and the repository in both
#            clusters, and the operator for the core, run on this host
#   record   scene.sh under asciinema, then a GIF and a text transcript
#   check    what the scene must have shown
#
# Environment: ROUTER_KUBECONFIG, STAND (the uncontained stand, /opt/unc),
# MODULE (its deploy/module/stand.sh), OUT (casts and logs).
# Usage: test/e2e/capabilities/run.sh setup|record|check
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../../.." && pwd)
: "${ROUTER_KUBECONFIG:?}" "${STAND:?}" "${MODULE:?}" "${OUT:?}"
W=$OUT/work
mkdir -p "$W" "$OUT"
HOST=$(ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')
PORT=8765
export KUBECONFIG=$W/kubeconfig PATH=$ROOT/bin:$STAND/bin:$PATH
NAME=r8-01-kubepkg-capabilities

setup() {
  echo "=== repository on http://$HOST:$PORT"
  local www=$W/www
  rm -rf "$www" "$W/dist" "$W/chart" && mkdir -p "$www/charts" "$W/dist"
  (cd "$ROOT" && GOOS=wasip1 GOARCH=wasm go build -o "$www/hello.wasm" ./test/e2e/capabilities/hello-wasm)
  local sum
  sum=$(sha256sum "$www/hello.wasm" | cut -d' ' -f1)
  cp -r "$HERE/charts/hello-wasm" "$W/chart"
  printf 'module:\n  url: http://%s:%s/hello.wasm\n  sha256: %s\n' "$HOST" "$PORT" "$sum" >"$W/chart/values.yaml"
  helm package "$W/chart" -d "$www/charts" >/dev/null
  helm repo index "$www/charts" --url "http://$HOST:$PORT/charts"
  setsid nohup python3 -m http.server "$PORT" --bind 0.0.0.0 -d "$www" >"$W/http.log" 2>&1 < /dev/null &
  for _ in $(seq 30); do curl -fs "http://$HOST:$PORT/charts/index.yaml" >/dev/null && break; sleep 1; done
  for f in "$HERE"/packages/*.yaml; do sed "s/__HOST__/$HOST:$PORT/" "$f" >"$W/dist/$(basename "$f")"; done
  kubepkg repo keygen "$W/key" >/dev/null
  kubepkg repo index "$W/dist" -o "$www/index.yaml" --sign-key "$W/key.key"

  echo "=== kubeconfig with the contexts router and uncontained"
  sudo cat "$STAND/admin.kubeconfig" >"$W/core.kubeconfig"
  cp "$ROUTER_KUBECONFIG" "$W/router.kubeconfig"
  kubectl --kubeconfig "$W/core.kubeconfig" config rename-context "$(kubectl --kubeconfig "$W/core.kubeconfig" config current-context)" uncontained >/dev/null
  kubectl --kubeconfig "$W/router.kubeconfig" config rename-context "$(kubectl --kubeconfig "$W/router.kubeconfig" config current-context)" router >/dev/null
  # Cluster and user names may clash between the two files.
  python3 - "$W/router.kubeconfig" "$W/core.kubeconfig" <<'PY'
import sys, yaml
for path, prefix in zip(sys.argv[1:], ["router-", "uncontained-"]):
    k = yaml.safe_load(open(path))
    for c in k["clusters"]: c["name"] = prefix + c["name"]
    for u in k["users"]: u["name"] = prefix + u["name"]
    for c in k["contexts"]:
        c["context"]["cluster"] = prefix + c["context"]["cluster"]
        c["context"]["user"] = prefix + c["context"]["user"]
    yaml.safe_dump(k, open(path, "w"))
PY
  KUBECONFIG=$W/router.kubeconfig:$W/core.kubeconfig kubectl config view --flatten >"$W/kubeconfig"
  kubectl config use-context uncontained >/dev/null

  for ctx in router uncontained; do
    echo "=== kubepkg CRDs and the repository in $ctx"
    kubectl --context $ctx apply --server-side -f "$ROOT/config/crd" >/dev/null
    kubectl --context $ctx wait --for=condition=Established crd --all --timeout=60s >/dev/null
    kubepkg --context $ctx repo add main "http://$HOST:$PORT/index.yaml" --public-key "$W/key.pub"
  done
  kubepkg --context uncontained search

  echo "=== operator for the core"
  setsid nohup "$ROOT/bin/kubepkg-operator" --kubeconfig "$W/core.kubeconfig" --cache-dir "$W/cache" \
    --metrics-bind-address 0 --health-probe-bind-address 0 >"$OUT/operator.log" 2>&1 < /dev/null &
  echo $! >"$W/operator.pid"
  sleep 5
  kill -0 "$(cat "$W/operator.pid")" || { tail -40 "$OUT/operator.log"; exit 1; }
}

record() {
  STAND=$STAND MODULE=$MODULE script -qec "asciinema rec --overwrite -q --cols 120 --rows 40 -c '$HERE/scene.sh' $OUT/$NAME.cast" /dev/null
  agg --font-size 14 --idle-time-limit 2 "$OUT/$NAME.cast" "$OUT/$NAME.gif"
  python3 -c 'import json, sys
for line in open(sys.argv[1]).readlines()[1:]:
    e = json.loads(line)
    if e[1] == "o": sys.stdout.write(e[2])' "$OUT/$NAME.cast" | sed 's/\x1b\[[0-9;]*m//g' | tr -d '\r' >"$OUT/$NAME.txt"
}

check() {
  local t=$OUT/$NAME.txt fails=0
  expect() { grep -qF -- "$1" "$t" && echo "ok: $2" || { echo "FAIL: $2 ($1)"; fails=1; }; }
  [ "$(grep -cF 'podinfo needs workload:container, which this cluster does not provide' "$t")" = 2 ] &&
    echo "ok: podinfo refused twice, on the router and on the core without the module" ||
    { echo "FAIL: podinfo not refused twice"; fails=1; }
  expect "Deployment podinfo/podinfo" "the refusal names the Deployment"
  expect "To provide it: install the container module" "the refusal says how to provide containers"
  expect "hello from WebAssembly (wasip1/wasm)" "hello-wasm runs on a machine"
  [ "$(kubectl --context uncontained get packages.kubepkg.dev podinfo -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}')" = True ] &&
    echo "ok: podinfo Ready after the module" || { echo "FAIL: podinfo not Ready"; fails=1; }
  [ -n "$(kubectl --context uncontained -n podinfo get pods --field-selector=status.phase=Running -o name)" ] &&
    echo "ok: a podinfo pod runs" || { echo "FAIL: no podinfo pod runs"; fails=1; }
  [ "$(kubectl --context router get packages.kubepkg.dev -o name | grep -c .)" = 0 ] &&
    echo "ok: nothing written on the router" || { echo "FAIL: the router got Packages"; fails=1; }
  return $fails
}

case ${1:-} in
setup | record | check) "$1" ;;
*) echo "usage: $0 setup|record|check" >&2; exit 1 ;;
esac
