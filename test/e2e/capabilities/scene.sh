#!/usr/bin/env bash
# The scene recorded for docs/guides/workloads.md: the same chart refused on
# a kuberoot router and on the uncontained core, a WebAssembly package on
# the core's machines, then the container module installed and the chart
# running in a pod. run.sh sets the stand up and records this with
# asciinema. KUBECONFIG has the contexts router and uncontained; STAND is
# the uncontained stand directory and MODULE its deploy/module/stand.sh.
set -uo pipefail
show() {
  printf '\033[1;32m$\033[0m %s\n' "$*"
  sleep 1
  bash -c "$*"
  echo
  sleep "${PAUSE:-2}"
}
note() { printf '\033[1;34m# %s\033[0m\n' "$*"; sleep 1; }

note "A kuberoot router: its API server is the generic control plane, it runs no pods"
show "kubectl --context router get pods -A"
show "kubepkg --context router install podinfo --yes"

note "The uncontained core: the generic control plane, machines that join it, no pods"
show "kubectl --context uncontained get machines"
show "kubepkg --context uncontained install podinfo --yes"

note "A package that requires workload:wasm runs on the machines"
show "kubepkg --context uncontained install hello-wasm --yes"
show "kubectl --context uncontained wait packages.kubepkg.dev/hello-wasm --for=condition=Ready --timeout=300s"
show "kubectl --context uncontained -n hello-wasm get runs"
run=$(kubectl --context uncontained -n hello-wasm get runs -o jsonpath='{.items[0].metadata.name}')
PAUSE=1 show "sleep 6; kubectl --context uncontained -n hello-wasm get run $run -o jsonpath='{range .status.output[*]}{@}{\"\\n\"}{end}' | tail -3"

note "Install the container module: one kubectl apply"
show "kubectl --context uncontained apply -f $STAND/module-registration.yaml"
show "kubectl --context uncontained wait resourcedelegation/containers --for=condition=Available --timeout=120s"
note "The module's node joins: containerd, kubelet and kube-proxy on this host"
show "sudo S=$STAND $MODULE node >$STAND/node.log 2>&1 && kubectl --context uncontained get nodes"

note "The same command now installs podinfo, and its pod runs"
show "kubepkg --context uncontained install podinfo --yes"
show "kubectl --context uncontained wait packages.kubepkg.dev/podinfo --for=condition=Ready --timeout=600s"
show "kubectl --context uncontained -n podinfo get pods"
show "kubepkg --context uncontained list"
