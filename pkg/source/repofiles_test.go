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

package source

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestParseFileURL(t *testing.T) {
	for _, c := range []struct{ in, ref, file string }{
		{"oci://reg.internal/a/b:index/index.yaml", "reg.internal/a/b:index", "index.yaml"},
		{"oci://10.10.1.254:7788/kuberoot-dev.github.io/kubepkg-recipes:index/root/1.yaml", "10.10.1.254:7788/kuberoot-dev.github.io/kubepkg-recipes:index", "root/1.yaml"},
		{"oci://reg/r@sha256:abc/index.yaml.sig", "reg/r@sha256:abc", "index.yaml.sig"},
	} {
		ref, file, err := ParseFileURL(c.in)
		if err != nil || ref != c.ref || file != c.file {
			t.Errorf("ParseFileURL(%q) = %q, %q, %v; want %q, %q", c.in, ref, file, err, c.ref, c.file)
		}
	}
	for _, bad := range []string{"https://x/index.yaml", "oci://reg", "oci://reg/repo/index.yaml", "oci://reg/repo:tag", "oci://reg/repo:tag/../x"} {
		if _, _, err := ParseFileURL(bad); err == nil {
			t.Errorf("ParseFileURL(%q) accepted", bad)
		}
	}
}

func TestMirrorIndexURL(t *testing.T) {
	got := MirrorIndexURL("oci://10.10.1.254:7788/", "https://kuberoot-dev.github.io/kubepkg-recipes/index.yaml")
	if want := "oci://10.10.1.254:7788/kuberoot-dev.github.io/kubepkg-recipes:index/index.yaml"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	// Files next to the index resolve into the same artifact.
	ref, file, err := ParseFileURL(strings.TrimSuffix(got, "index.yaml") + "root/2.yaml")
	if err != nil || ref != "10.10.1.254:7788/kuberoot-dev.github.io/kubepkg-recipes:index" || file != "root/2.yaml" {
		t.Fatalf("sibling: %q %q %v", ref, file, err)
	}
}

func TestPushAndFetchRepositoryFiles(t *testing.T) {
	host := newMemRegistry(t)
	ctx := context.Background()
	files := map[string][]byte{"index.yaml": []byte("packages: {}\n"), "index.yaml.sig": []byte("sig"), "root/1.yaml": []byte("root")}
	if _, err := PushFiles(ctx, files, "oci://"+host+"/mirror/example.org:index", PushOptions{PlainHTTP: true}); err != nil {
		t.Fatal(err)
	}
	base := "oci://" + host + "/mirror/example.org:index/"
	// TLS by default: the registry is plain HTTP only where listed.
	if _, err := (&Fetcher{}).FetchFile(ctx, base+"index.yaml", 1<<20); err == nil {
		t.Fatal("fetched over TLS from a plain HTTP registry")
	}
	ctx = WithPlainHTTP(ctx, []string{host})
	f := &Fetcher{}
	for name, want := range files {
		got, err := f.FetchFile(ctx, base+name, 1<<20)
		if err != nil || string(got) != string(want) {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
	if _, err := f.FetchFile(ctx, base+"root/2.yaml", 1<<20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing file: %v, want ErrNotFound", err)
	}
	if _, err := f.FetchFile(ctx, "oci://"+host+"/mirror/other:nothere/index.yaml", 1<<20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing artifact: %v, want ErrNotFound", err)
	}
	if _, err := f.FetchFile(ctx, base+"index.yaml", 4); err == nil {
		t.Fatal("limit ignored")
	}
}
