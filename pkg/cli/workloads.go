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

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kuberoot-dev/kubepkg/api/v1"
	"github.com/kuberoot-dev/kubepkg/pkg/backend"
	"github.com/kuberoot-dev/kubepkg/pkg/controller"
	"github.com/kuberoot-dev/kubepkg/pkg/repo"
	"github.com/kuberoot-dev/kubepkg/pkg/resolve"
	"github.com/kuberoot-dev/kubepkg/pkg/source"
	"github.com/kuberoot-dev/kubepkg/pkg/workload"
)

// checkWorkloads refuses a plan that installs packages whose charts run
// pods on a cluster that runs none, before anything is written: each such
// package needs workload:container without declaring it. A package that
// names a kind of workload in its requirements is taken at its word; the
// resolver has already checked those.
func checkWorkloads(ctx context.Context, c client.Client, store *repo.Store, policy repo.Policy, w controller.Workloads, steps []Step) error {
	provided, err := w.Workloads(ctx)
	if err != nil {
		return fmt.Errorf("find the kinds of workload the cluster runs: %w", err)
	}
	if provided[workload.Container] {
		return nil
	}
	var repos v1.RepositoryList
	if err := c.List(ctx, &repos); err != nil {
		return err
	}
	var hosts []string
	for _, r := range repos.Items {
		hosts = append(hosts, r.Spec.PlainHTTPRegistries...)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	work, err := os.MkdirTemp("", "kubepkg-workloads-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	prep := &controller.OCIPreparer{
		Fetcher: &source.Fetcher{CacheDir: filepath.Join(cache, "kubepkg"), PlainHTTPRegistries: source.NewRegistries(hosts...)},
		WorkDir: work,
	}
	var needed []workload.Needed
	for _, s := range steps {
		if s.Action == resolve.ActionKeep {
			continue
		}
		spec, err := admittedSpec(ctx, store, policy, s.Name, s.To)
		if err != nil {
			return err
		}
		name := s.Variant
		if name == "" {
			name = "default"
		}
		var v *v1.Variant
		for i := range spec.Variants {
			if spec.Variants[i].Name == name {
				v = &spec.Variants[i]
			}
		}
		if v == nil {
			continue
		}
		var caps []string
		for _, q := range v.Requires {
			caps = append(caps, q.Capability)
		}
		if workload.Declared(caps) {
			continue
		}
		src := &v1.PackageSource{Spec: *spec}
		src.Name = s.Name
		var comps []backend.Component
		for i := range v.Components {
			comp := &v.Components[i]
			if comp.Install == nil {
				continue
			}
			bc := backend.Component{Package: s.Name, Name: comp.Name, ReleaseName: controller.ReleaseName(*comp),
				Namespace: comp.Install.Namespace, Values: s.Passed.Values[comp.Name]}
			if _, err := prep.Prepare(ctx, src, v, comp, &bc); err != nil {
				return fmt.Errorf("look at what %s runs: %w", s.Name, err)
			}
			comps = append(comps, bc)
		}
		if objects := controller.PodObjectsOf(comps); len(objects) > 0 {
			needed = append(needed, workload.Needed{Package: s.Name, Capability: workload.Container, Objects: objects})
		}
	}
	if len(needed) > 0 {
		return errors.New(workload.Refusal(needed))
	}
	return nil
}
