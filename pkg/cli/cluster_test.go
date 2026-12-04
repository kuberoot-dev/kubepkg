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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/rest"
)

func TestCheckServedReportsAFailedDiscovery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "etcd is down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	err := checkServed(&rest.Config{Host: srv.URL}, "kubepkg.dev")
	if err == nil || !strings.Contains(err.Error(), "read the API groups of the cluster") {
		t.Fatalf("err = %v, want the discovery failure", err)
	}
}

func TestCheckServedNamesAMissingGroup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			_, _ = w.Write([]byte(`{"kind":"APIVersions","versions":["v1"]}`))
		default:
			_, _ = w.Write([]byte(`{"kind":"APIGroupList","apiVersion":"v1","groups":[]}`))
		}
	}))
	defer srv.Close()
	err := checkServed(&rest.Config{Host: srv.URL}, "kubepkg.dev")
	if err == nil || !strings.Contains(err.Error(), "does not serve kubepkg.dev") {
		t.Fatalf("err = %v, want kubepkg.dev reported as not served", err)
	}
}
