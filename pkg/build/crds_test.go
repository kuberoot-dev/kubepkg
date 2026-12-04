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

package build

import (
	"os"
	"path/filepath"
	"testing"
)

// A crds directory outside a chart is left alone; a Chart.yaml that cannot
// be read is an error, not a reason to skip the chart's CRDs.
func TestEditChartCRDsSkipsOnlyDirectoriesWithoutAChart(t *testing.T) {
	chart := t.TempDir()
	writeFile(t, filepath.Join(chart, "Chart.yaml"), "apiVersion: v2\nname: c\nversion: 1.0.0\n")
	writeFile(t, filepath.Join(chart, "files/crds/x.yaml"), crdDoc("xs.example.com"))
	if err := editChartCRDs(chart, nil, nil); err != nil {
		t.Fatalf("crds directory without a chart: %v", err)
	}

	broken := filepath.Join(chart, "charts/broken")
	writeFile(t, filepath.Join(broken, "crds/y.yaml"), crdDoc("ys.example.com"))
	// A symlink to itself: stat fails with a loop, not with "not exist".
	if err := os.Symlink("Chart.yaml", filepath.Join(broken, "Chart.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := editChartCRDs(chart, nil, nil); err == nil {
		t.Fatal("an unreadable Chart.yaml was skipped silently")
	}
}
