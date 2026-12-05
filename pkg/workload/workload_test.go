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

package workload

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
)

func TestPodObjects(t *testing.T) {
	docs := []string{`
# Source: podinfo/templates/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: podinfo
  namespace: demo
---
apiVersion: v1
kind: Service
metadata: {name: podinfo}
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: backup}
`, `apiVersion: v1
kind: List
items:
- {apiVersion: v1, kind: Pod, metadata: {name: one}}
- {apiVersion: v1, kind: ConfigMap, metadata: {name: two}}
`, `apiVersion: uncontained.dev/v1alpha1
kind: Program
metadata: {name: hello}
`, `apiVersion: v1
kind: Pod
metadata:
  name: podinfo-test
  annotations: {"helm.sh/hook": "test"}
`, `apiVersion: batch/v1
kind: Job
metadata:
  name: migrate
  annotations: {"helm.sh/hook": "pre-install,pre-upgrade"}
`, "NOTES: not yaml: [", ""}
	got := PodObjects(docs, "apps")
	want := []string{"CronJob apps/backup", "Deployment demo/podinfo", "Job apps/migrate", "Pod apps/one"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PodObjects = %v, want %v", got, want)
	}
	if PodObjects([]string{"kind: ConfigMap\nmetadata: {name: x}"}, "") == nil {
		t.Fatal("no objects must be an empty list, not nil")
	}
}

func TestDeclared(t *testing.T) {
	if Declared([]string{"api:cert-manager.io/v1", "app:chrome"}) {
		t.Fatal("api: and app: capabilities are not kinds of workload")
	}
	if !Declared([]string{"api:x/v1", "workload:wasm"}) {
		t.Fatal("workload:wasm is a kind of workload")
	}
}

const machines = `{"items": [
 {"status": {"capabilities": ["exec", "wasm", "container:linux/amd64;isolation=chroot"],
             "conditions": [{"type": "Ready", "status": "True"}]}},
 {"status": {"capabilities": ["app:chrome@131"], "conditions": [{"type": "Ready", "status": "True"}]}},
 {"status": {"capabilities": ["app:firefox@140"], "conditions": [{"type": "Ready", "status": "False"}]}}
]}`

func TestMachineCapabilities(t *testing.T) {
	got, err := MachineCapabilities([]byte(machines))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{Process: true, Wasm: true, "app:chrome": true, "app:chrome@131": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MachineCapabilities = %v, want %v", got, want)
	}
}

// apiServer answers discovery like a generic control plane with
// uncontained.dev, and with pods and nodes when containers is set.
func apiServer(t *testing.T, containers bool) *httptest.Server {
	t.Helper()
	core := `{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"namespaces","namespaced":false,"kind":"Namespace","verbs":["get","list"]}`
	if containers {
		core += `,{"name":"pods","namespaced":true,"kind":"Pod","verbs":["get","list"]},{"name":"nodes","namespaced":false,"kind":"Node","verbs":["get","list"]}`
	}
	core += `]}`
	routes := map[string]string{
		"/api":    `{"kind":"APIVersions","versions":["v1"],"serverAddressByClientCIDRs":[]}`,
		"/api/v1": core,
		"/apis": `{"kind":"APIGroupList","apiVersion":"v1","groups":[{"name":"uncontained.dev",
			"versions":[{"groupVersion":"uncontained.dev/v1alpha1","version":"v1alpha1"}],
			"preferredVersion":{"groupVersion":"uncontained.dev/v1alpha1","version":"v1alpha1"}}]}`,
		"/apis/uncontained.dev/v1alpha1": `{"kind":"APIResourceList","groupVersion":"uncontained.dev/v1alpha1",
			"resources":[{"name":"machines","namespaced":false,"kind":"Machine","verbs":["get","list"]}]}`,
		"/apis/uncontained.dev/v1alpha1/machines": machines,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFromCluster(t *testing.T) {
	for _, containers := range []bool{false, true} {
		srv := apiServer(t, containers)
		dc, err := discovery.NewDiscoveryClientForConfig(&rest.Config{Host: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		got, err := FromCluster(context.Background(), dc)
		if err != nil {
			t.Fatal(err)
		}
		if got[Container] != containers {
			t.Errorf("containers=%v: workload:container = %v", containers, got[Container])
		}
		if !got[Process] || !got[Wasm] || !got["app:chrome"] {
			t.Errorf("containers=%v: machine capabilities missing: %v", containers, got)
		}
	}
}

func TestRefusal(t *testing.T) {
	msg := Refusal([]Needed{
		{Package: "podinfo", Capability: Container, Objects: []string{"Deployment podinfo/podinfo"}},
		{Package: "viewer", Capability: "app:chrome"},
	})
	for _, want := range []string{
		"podinfo needs workload:container, which this cluster does not provide",
		"  Deployment podinfo/podinfo",
		"install the container module",
		"viewer requires app:chrome",
		"join a machine that has chrome installed",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal lacks %q:\n%s", want, msg)
		}
	}
}
