#!/usr/bin/env bash
# Boots a kuberoot router image (generic control plane, no pods) on a
# QEMU/KVM machine and leaves it running: installed from its image, booted
# from its disk, cluster API ready. Writes <stand>/router.kubeconfig, which
# reaches the cluster API through QEMU's forward on 127.0.0.1:6413.
# Needs /dev/kvm, qemu-system-x86_64, OVMF, kubectl, go, a kuberoot checkout
# (its cmd/mkimage writes the medium) and the bridge of its
# hack/e2e/bridge.sh.
# Usage: test/e2e/capabilities/router.sh up|down <artifacts> <stand> <kuberoot checkout>
set -euo pipefail
cmd=${1:?up or down}
ART=$(cd "${2:?artifacts required}" && pwd)
V=${3:?stand directory required}
KR=$(cd "${4:?kuberoot checkout required}" && pwd)
mkdir -p "$V"
V=$(cd "$V" && pwd)
VERSION=$(cat "$ART/VERSION")
OVMF_CODE=${OVMF_CODE:-/usr/share/OVMF/OVMF_CODE_4M.fd}
OVMF_VARS=${OVMF_VARS:-/usr/share/OVMF/OVMF_VARS_4M.fd}
IP=10.10.0.11

log() { echo "=== $(date -u +%H:%M:%S) router: $*"; }
until_ok() {
  local deadline=$(($(date +%s) + $1))
  shift
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt $deadline ] || return 1
    sleep 5
  done
}
nk() { kubectl --kubeconfig "$V/trust/admin.kubeconfig" --server https://127.0.0.1:5010 --request-timeout=20s "$@"; }
vm() { # vm [media image]
  local d=$V/n1
  mkdir -p "$d"
  [ -f "$d/sys.qcow2" ] || qemu-img create -q -f qcow2 "$d/sys.qcow2" 20G
  [ -f "$d/vars.fd" ] || cp "$OVMF_VARS" "$d/vars.fd"
  local drives=()
  [ -z "${1:-}" ] || drives+=(-drive "file=$1,format=raw,if=virtio,snapshot=on")
  drives+=(-drive "file=$d/sys.qcow2,format=qcow2,if=virtio")
  qemu-system-x86_64 -name router -enable-kvm -cpu host -smp 2 -m 2048 -machine q35 \
    -drive if=pflash,format=raw,readonly=on,file="$OVMF_CODE" \
    -drive if=pflash,format=raw,file="$d/vars.fd" \
    "${drives[@]}" \
    -netdev user,id=n0,hostfwd=tcp:127.0.0.1:5010-:50000,hostfwd=tcp:127.0.0.1:6413-:6443 \
    -device virtio-net-pci,netdev=n0,mac=52:54:00:00:01:01 \
    -netdev tap,id=n1,ifname=e2etap1,script=no,downscript=no -device virtio-net-pci,netdev=n1,mac=52:54:00:01:01:01 \
    -chardev socket,id=ser0,path="$d/serial.sock",server=on,wait=off,logfile="$d/console.log",logappend=on \
    -serial chardev:ser0 -display none -daemonize -pidfile "$d/pid"
}
stop() {
  local d=$V/n1
  [ -f "$d/pid" ] && kill "$(cat "$d/pid" 2>/dev/null)" 2>/dev/null || true
  for _ in $(seq 30); do [ -f "$d/pid" ] && kill -0 "$(cat "$d/pid")" 2>/dev/null || break; sleep 1; done
  rm -f "$d/pid"
}
booted() { nk get bootentries -o jsonpath='{range .items[?(@.status.booted==true)]}{.status.release} {.status.state}{end}'; }
slot_good() { [ "$(booted)" = "$VERSION Good" ]; }
rebooted() { grep -q 'reboot: Restarting system' "$V/n1/console.log"; }

case $cmd in
down) stop; exit 0 ;;
up) ;;
*) echo "usage: $0 up|down <artifacts> <stand> <kuberoot>" >&2; exit 1 ;;
esac
log "image $VERSION"
(cd "$KR" && go run ./cmd/mkimage -arch amd64 -artifacts "$ART" -version "$VERSION" -trust "$V/trust" \
  -out "$V/media.img" -args "kuberoot.nameserver=1.1.1.1 kuberoot.ip=eth1:$IP/24") >/dev/null
vm "$V/media.img"
until_ok 600 nk get osconfigs || { log "no node API on the live system"; exit 1; }
nk create -f - >/dev/null <<EOT
apiVersion: node.kuberoot.dev/v1alpha1
kind: Installation
metadata: {name: install}
spec: {disk: vdb, reboot: true}
EOT
until_ok 900 rebooted || { log "installation did not finish"; exit 1; }
stop
vm
until_ok 600 slot_good || { log "did not boot its installed slot ($(booted || true))"; exit 1; }
nk get kubeconfig admin -o jsonpath='{.kubeconfig}' >"$V/router.kubeconfig"
kubectl --kubeconfig "$V/router.kubeconfig" config set-cluster \
  "$(kubectl --kubeconfig "$V/router.kubeconfig" config view -o jsonpath='{.clusters[0].name}')" \
  --server https://127.0.0.1:6413 --tls-server-name "$IP" >/dev/null
until_ok 600 kubectl --kubeconfig "$V/router.kubeconfig" get --raw /readyz || { log "cluster API not ready"; exit 1; }
until_ok 300 kubectl --kubeconfig "$V/router.kubeconfig" get crd safeguards.router.kuberoot.dev || { log "add-ons not applied"; exit 1; }
log "cluster API ready: $(kubectl --kubeconfig "$V/router.kubeconfig" version -o json | python3 -c 'import json,sys; print(json.load(sys.stdin)["serverVersion"]["gitVersion"])')"
