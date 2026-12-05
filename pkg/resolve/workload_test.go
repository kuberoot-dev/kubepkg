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

package resolve

import (
	"strings"
	"testing"
)

func TestResolveWorkloadFromCluster(t *testing.T) {
	cat := Catalog{"hello-wasm": {rel("hello-wasm", "1.0.0", needsCap("workload:wasm"))}}
	st := installed()
	if _, err := Resolve(cat, st, []Request{{Name: "hello-wasm"}}); err == nil ||
		!strings.Contains(err.Error(), "requires workload:wasm, which this cluster does not provide") {
		t.Fatalf("without wasm machines: err = %v", err)
	}
	st.Provided = map[string]bool{"workload:wasm": true}
	p, err := Resolve(cat, st, []Request{{Name: "hello-wasm"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := summary(p); got != "hello-wasm:install:1.0.0" {
		t.Fatalf("plan = %s", got)
	}
}

func TestCheckWorkload(t *testing.T) {
	reqs := []Requirement{{Capability: "workload:container"}, {Capability: "app:chrome"}}
	st := installed()
	st.Provided = map[string]bool{"app:chrome": true}
	unmet, err := Check(reqs, st)
	if err != nil {
		t.Fatal(err)
	}
	if len(unmet) != 1 || !strings.Contains(unmet[0].String(), "capability workload:container: the cluster does not provide it; install the container module") {
		t.Fatalf("unmet = %v", unmet)
	}
}
