# Kinds of workload: pods, processes, WebAssembly

Not every cluster runs pods. A Kubernetes API server built on the generic control plane of [KEP-4080](https://github.com/kubernetes/enhancements/issues/4080) keeps namespaces, secrets, RBAC, CRDs and the rest of the API machinery, but serves no pods, nodes or services. The kuberoot router and gateway distributions run on such an API server and configure the machine itself through it. The [uncontained](https://github.com/tym83/uncontained) core is another one: machines with any operating system join it and run OS processes, WebAssembly modules and installed applications, and its container module can bring pods back when they are needed.

A chart with a Deployment installed into such a cluster would never become ready, because nothing would ever run its pods. kubepkg therefore knows which kind of workload a package needs and which kinds the cluster provides, and it refuses a package the cluster cannot run before it writes anything.

## Capabilities for kinds of workload

A package declares the kind of workload it needs as a requirement on a capability, like any other requirement:

| Capability | Provided when |
|---|---|
| `workload:container` | the cluster serves `pods` and `nodes` in the core API group |
| `workload:process` | a Ready machine reports the `exec` capability |
| `workload:wasm` | a Ready machine reports the `wasm` capability |
| `app:<name>` | a Ready machine reports an installed application `app:<name>@<major>` |

Only the cluster provides these capabilities, in the same way that it provides `api:<group>/<version>` capabilities by serving an API. kubepkg reads them through discovery and plain API requests: the resources of the core group, and the `status.capabilities` of the `machines` in the `uncontained.dev` group when the cluster serves that group. It does not depend on uncontained's code.

A package for uncontained's machines says what it runs:

```yaml
apiVersion: kubepkg.dev/v1
kind: PackageSource
metadata:
  name: hello-wasm
spec:
  version: 1.0.0
  variants:
    - name: default
      requires:
        - {capability: "workload:wasm"}
      components:
        - name: hello
          chart: {repository: "https://charts.example.org", name: hello-wasm, version: 1.0.0}
          install: {namespace: hello-wasm}
```

## Packages that run pods

Most packages are charts written for clusters with pods, and they do not declare it. kubepkg renders their charts, with the values the package gets, as the release they will be installed as. If the result contains a Pod, Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job or CronJob, the package needs `workload:container`. Helm test hooks are not counted, because `helm install` does not create them.

A package that names any `workload:` capability in its requirements is taken at its word, and kubepkg does not look into its charts.

## What happens on a cluster without pods

`kubepkg plan` and `kubepkg install` refuse such a package before they write anything, and they explain which capability is missing, which objects need it and how to provide it:

```text
--8<-- "examples/workload-refusal.txt"
```

The operator applies the same rule to a `Package` written by other means. It sets `Ready=False` with the reason `RequirementsNotMet` and the same message, applies nothing, and checks again later, so that the package installs on its own once the cluster provides containers.

A package that declares a kind of workload the cluster lacks is refused by the resolver in the same way, for example `hello-wasm requires workload:wasm, which this cluster does not provide`.

## On a router, and on the uncontained core with and without its container module

The recording below was made by `.github/workflows/capabilities.yml` on one GitHub runner. It shows a kuberoot router on a QEMU machine and the uncontained core with one machine. podinfo, a chart with a Deployment, is refused on the router and on the core. hello-wasm, which requires `workload:wasm`, installs on the core and runs on its machine. After one `kubectl apply` of the container module and the start of its node, the same `kubepkg install podinfo` installs podinfo, and its pod runs.

![kubepkg on a router and on the uncontained core](../img/workloads.gif)

The recording is also available as an asciinema cast, `docs/img/workloads.cast`.
