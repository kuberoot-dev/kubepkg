/*
Copyright 2026 The kubepkg Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package workload knows what kind of workload a package needs and which
// kinds a cluster can run.
//
// A cluster that serves Pods and Nodes runs containers. One whose API
// server is the generic control plane of KEP-4080 serves neither, and runs
// containers only once a container module puts them back. Machines that
// join such a control plane (uncontained.dev) report what they run
// instead: OS processes, WebAssembly modules, installed applications.
// Packages say which of these they need with requirements on the
// capabilities below; a package whose charts contain Pod-bearing objects
// needs containers without saying so.
package workload

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"k8s.io/client-go/discovery"
	"sigs.k8s.io/yaml"
)

const (
	// Prefix marks a capability for a kind of workload.
	Prefix = "workload:"
	// Container is satisfied by a cluster that serves Pods and Nodes.
	Container = "workload:container"
	// Process is satisfied by a machine that runs OS processes.
	Process = "workload:process"
	// Wasm is satisfied by a machine that runs WebAssembly modules.
	Wasm = "workload:wasm"
	// AppPrefix marks an installed application a machine reports:
	// "app:<name>", or "app:<name>@<major>" for a major version.
	AppPrefix = "app:"
)

// IsCluster reports whether the cluster itself, not a package, provides a
// capability: a kind of workload or an application on its machines.
func IsCluster(capability string) bool {
	return strings.HasPrefix(capability, Prefix) || strings.HasPrefix(capability, AppPrefix)
}

// podKinds are the kinds that run Pods. A package that contains one of
// them runs containers.
var podKinds = map[string]bool{
	"Pod": true, "Deployment": true, "StatefulSet": true, "DaemonSet": true,
	"ReplicaSet": true, "ReplicationController": true, "Job": true, "CronJob": true,
}

// PodObjects lists the Pod-bearing objects in rendered manifests as
// "Kind namespace/name", sorted; an object that names no namespace is in
// namespace. Documents that are not objects (comments, notes) are skipped,
// and so are Helm test hooks, which run only on helm test.
func PodObjects(docs []string, namespace string) []string {
	seen := map[string]bool{}
	for _, doc := range docs {
		for _, part := range splitDocuments(doc) {
			var obj struct {
				Kind     string `json:"kind"`
				Metadata struct {
					Name        string            `json:"name"`
					Namespace   string            `json:"namespace"`
					Annotations map[string]string `json:"annotations"`
				} `json:"metadata"`
				Items []json.RawMessage `json:"items"`
			}
			if yaml.Unmarshal([]byte(part), &obj) != nil {
				continue
			}
			if strings.HasSuffix(obj.Kind, "List") && len(obj.Items) > 0 {
				var inner []string
				for _, it := range obj.Items {
					inner = append(inner, string(it))
				}
				for _, o := range PodObjects(inner, namespace) {
					seen[o] = true
				}
				continue
			}
			if !podKinds[obj.Kind] || helmTest(obj.Metadata.Annotations["helm.sh/hook"]) {
				continue
			}
			ns := obj.Metadata.Namespace
			if ns == "" {
				ns = namespace
			}
			name := obj.Metadata.Name
			if ns != "" {
				name = ns + "/" + name
			}
			seen[obj.Kind+" "+name] = true
		}
	}
	out := make([]string, 0, len(seen))
	for o := range seen {
		out = append(out, o)
	}
	sort.Strings(out)
	return out
}

// helmTest reports whether a helm.sh/hook annotation makes the object a
// test, which helm install does not create.
func helmTest(hooks string) bool {
	for _, h := range strings.Split(hooks, ",") {
		switch strings.TrimSpace(h) {
		case "test", "test-success", "test-failure":
			return true
		}
	}
	return false
}

func splitDocuments(doc string) []string {
	var out []string
	var cur []string
	for _, line := range strings.Split(doc, "\n") {
		if strings.TrimRight(line, " \t\r") == "---" {
			out = append(out, strings.Join(cur, "\n"))
			cur = nil
			continue
		}
		cur = append(cur, line)
	}
	return append(out, strings.Join(cur, "\n"))
}

// Declared reports whether requirements name a kind of workload. A package
// that does is taken at its word: its charts are not looked at for Pods.
func Declared(capabilities []string) bool {
	for _, c := range capabilities {
		if strings.HasPrefix(c, Prefix) {
			return true
		}
	}
	return false
}

// MachineGroup is the API group whose machines report capabilities.
const MachineGroup = "uncontained.dev"

// FromCluster asks the API server which kinds of workload the cluster
// runs: containers when the core group serves pods and nodes, and what
// the Ready machines of MachineGroup report in status.capabilities, when
// the group is served. Only discovery and plain API requests are used.
func FromCluster(ctx context.Context, dc discovery.DiscoveryInterface) (map[string]bool, error) {
	out := map[string]bool{}
	core, err := dc.ServerResourcesForGroupVersion("v1")
	if err != nil {
		return nil, fmt.Errorf("discover core/v1: %w", err)
	}
	pods, nodes := false, false
	for _, r := range core.APIResources {
		switch r.Name {
		case "pods":
			pods = true
		case "nodes":
			nodes = true
		}
	}
	if pods && nodes {
		out[Container] = true
	}
	groups, err := dc.ServerGroups()
	if err != nil {
		return nil, err
	}
	for _, g := range groups.Groups {
		if g.Name != MachineGroup {
			continue
		}
		gv := g.PreferredVersion.GroupVersion
		res, err := dc.ServerResourcesForGroupVersion(gv)
		if err != nil {
			return nil, fmt.Errorf("discover %s: %w", gv, err)
		}
		served := false
		for _, r := range res.APIResources {
			served = served || r.Name == "machines"
		}
		if !served {
			break
		}
		raw, err := dc.RESTClient().Get().AbsPath("/apis", gv, "machines").DoRaw(ctx)
		if err != nil {
			return nil, fmt.Errorf("list machines: %w", err)
		}
		caps, err := MachineCapabilities(raw)
		if err != nil {
			return nil, err
		}
		for c := range caps {
			out[c] = true
		}
	}
	return out, nil
}

// MachineCapabilities reads a list of Machines and returns the capabilities
// their Ready machines give the cluster: "exec" is workload:process,
// "wasm" workload:wasm, and "app:<name>@<major>" both app:<name> and
// itself.
func MachineCapabilities(list []byte) (map[string]bool, error) {
	var ml struct {
		Items []struct {
			Status struct {
				Capabilities []string `json:"capabilities"`
				Conditions   []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(list, &ml); err != nil {
		return nil, fmt.Errorf("read machines: %w", err)
	}
	out := map[string]bool{}
	for _, m := range ml.Items {
		ready := false
		for _, c := range m.Status.Conditions {
			ready = ready || (c.Type == "Ready" && c.Status == "True")
		}
		if !ready {
			continue
		}
		for _, c := range m.Status.Capabilities {
			switch {
			case c == "exec":
				out[Process] = true
			case c == "wasm":
				out[Wasm] = true
			case strings.HasPrefix(c, AppPrefix):
				out[c] = true
				if name, _, ok := strings.Cut(c, "@"); ok {
					out[name] = true
				}
			}
		}
	}
	return out, nil
}

// Hint says how a cluster gets a capability it lacks.
func Hint(capability string) string {
	switch {
	case capability == Container:
		return "install the container module (kubectl apply its ResourceDelegation and APIServices), or use a cluster that runs pods"
	case capability == Process:
		return "join a machine that runs processes (an uncontained agent with exec)"
	case capability == Wasm:
		return "join a machine that runs WebAssembly modules (an uncontained agent)"
	case strings.HasPrefix(capability, AppPrefix):
		return "join a machine that has " + strings.TrimPrefix(capability, AppPrefix) + " installed"
	}
	return "join a machine that provides it"
}

// Needed is one package that needs a kind of workload the cluster lacks.
type Needed struct {
	Package    string
	Capability string
	// Objects are what needs it, when the requirement was found in the
	// package's charts rather than declared.
	Objects []string
}

// Refusal explains packages that cannot be installed because the cluster
// lacks the kind of workload they need.
func Refusal(needed []Needed) string {
	var b strings.Builder
	for i, n := range needed {
		if i > 0 {
			b.WriteString("\n")
		}
		if len(n.Objects) > 0 {
			fmt.Fprintf(&b, "%s needs %s, which this cluster does not provide: it serves no pods and nodes.\n", n.Package, n.Capability)
			b.WriteString("These objects run pods:\n")
			for _, o := range n.Objects {
				fmt.Fprintf(&b, "  %s\n", o)
			}
		} else {
			fmt.Fprintf(&b, "%s requires %s, which this cluster does not provide.\n", n.Package, n.Capability)
		}
		fmt.Fprintf(&b, "To provide it: %s.\n", Hint(n.Capability))
	}
	return strings.TrimRight(b.String(), "\n")
}
