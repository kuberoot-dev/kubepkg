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

package controller

import (
	"sort"

	"github.com/kuberoot-dev/kubepkg/api/v1"
	"github.com/kuberoot-dev/kubepkg/pkg/backend"
	"github.com/kuberoot-dev/kubepkg/pkg/build"
	"github.com/kuberoot-dev/kubepkg/pkg/resolve"
	"github.com/kuberoot-dev/kubepkg/pkg/workload"
)

// missingWorkload says why a package cannot be applied when its charts run
// pods and the cluster runs none: the implicit requirement
// workload:container, which a package that names a kind of workload in its
// requirements does not get. Nothing is said when the cluster's kinds of
// workload are unknown.
func (r *PackageReconciler) missingWorkload(pkg *v1.Package, v *v1.Variant, st resolve.State, d *desiredState) (string, bool) {
	if _, ok := r.APIs.(Workloads); !ok || st.Provided[workload.Container] {
		return "", false
	}
	if workload.Declared(capabilities(requirementsOf(pkg, v))) {
		return "", false
	}
	var comps []backend.Component
	for _, c := range append(append([]desiredComponent{}, d.hooks...), d.components...) {
		comps = append(comps, c.backend)
	}
	objects := PodObjectsOf(comps)
	if len(objects) == 0 {
		return "", false
	}
	return workload.Refusal([]workload.Needed{{Package: pkg.Name, Capability: workload.Container, Objects: objects}}), true
}

// PodObjectsOf renders the charts of components that are on disk with
// their values and lists the Pod-bearing objects in them. A chart that
// does not render without the values kept in Secrets is left out.
func PodObjectsOf(comps []backend.Component) []string {
	var out []string
	for _, c := range comps {
		if c.ChartDir == "" {
			continue
		}
		docs, err := build.RenderRelease(c.ChartDir, c.Values, c.ReleaseName, c.Namespace)
		if err != nil {
			continue
		}
		out = append(out, workload.PodObjects(docs, c.Namespace)...)
	}
	sort.Strings(out)
	return out
}

func capabilities(reqs []resolve.Requirement) []string {
	var out []string
	for _, q := range reqs {
		if q.Capability != "" {
			out = append(out, q.Capability)
		}
	}
	return out
}
