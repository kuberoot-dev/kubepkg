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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
)

// A repository's files (index.yaml, its signatures, the versions of its
// root) can live in an OCI registry as one artifact, each file a layer
// titled with its path. A repository URL then names the artifact and the
// file in it:
//
//	oci://registry.internal/kuberoot-dev.github.io/kubepkg-recipes:index/index.yaml
//
// Everything up to the tag (or digest) is the artifact, the rest is the
// path of the file. The files next to the index (index.yaml.sig,
// root/1.yaml) resolve as they would over HTTP, so a mirror needs no web
// server besides its registry.

// Media types of a repository files artifact.
const (
	RepositoryArtifactType  = "application/vnd.kubepkg.repository.v1"
	RepositoryFileMediaType = "application/vnd.kubepkg.repository.file.v1"
)

// IndexTag is the tag a mirror keeps a repository's files under.
const IndexTag = "index"

// ParseFileURL splits oci://<registry>/<repository>:<tag>/<file> (or
// @sha256:<hex> in place of :<tag>) into the artifact reference and the
// file's path in it.
func ParseFileURL(u string) (ref, file string, err error) {
	rest, ok := strings.CutPrefix(u, "oci://")
	if !ok {
		return "", "", fmt.Errorf("%q is not an oci:// URL", u)
	}
	host, repoPath, ok := strings.Cut(rest, "/")
	if !ok || host == "" {
		return "", "", fmt.Errorf("%q names no repository", u)
	}
	at := strings.IndexAny(repoPath, ":@")
	if at < 0 {
		return "", "", fmt.Errorf("%q has no tag or digest before the file path, e.g. oci://%s/%s:%s/index.yaml", u, host, strings.TrimSuffix(repoPath, "/"), IndexTag)
	}
	slash := strings.Index(repoPath[at:], "/")
	if slash < 0 {
		return "", "", fmt.Errorf("%q has no file path after the tag, e.g. %s/index.yaml", u, u)
	}
	ref, file = host+"/"+repoPath[:at+slash], path.Clean(repoPath[at+slash+1:])
	if file == "." || strings.HasPrefix(file, "../") || file == ".." || strings.HasPrefix(file, "/") {
		return "", "", fmt.Errorf("%q has no file path after the tag", u)
	}
	return ref, file, nil
}

// MirrorIndexURL is where the index published at indexURL lives in a
// mirror filled by kubepkg bundle import: the repository's directory keeps
// its place under the mirror (see MirrorPath), tagged IndexTag.
//
//	https://kuberoot-dev.github.io/kubepkg-recipes/index.yaml
//	  -> oci://<mirror>/kuberoot-dev.github.io/kubepkg-recipes:index/index.yaml
func MirrorIndexURL(mirror, indexURL string) string {
	dir, file := path.Split(strings.TrimSuffix(trimScheme(indexURL), "/"))
	return strings.TrimSuffix(mirror, "/") + "/" + MirrorPath(dir) + ":" + IndexTag + "/" + file
}

func trimScheme(u string) string {
	for _, s := range []string{"oci://", "https://", "http://"} {
		if v, ok := strings.CutPrefix(u, s); ok {
			return v
		}
	}
	return u
}

type plainHTTPKey struct{}

// WithPlainHTTP returns a context in which the registry hosts listed are
// reached without TLS by FetchFile, as a Repository's plainHTTPRegistries
// say for its own files.
func WithPlainHTTP(ctx context.Context, hosts []string) context.Context {
	if len(hosts) == 0 {
		return ctx
	}
	prev, _ := ctx.Value(plainHTTPKey{}).([]string)
	return context.WithValue(ctx, plainHTTPKey{}, append(slices.Clone(prev), hosts...))
}

func plainHTTPFromContext(ctx context.Context, host string) bool {
	hosts, _ := ctx.Value(plainHTTPKey{}).([]string)
	return slices.Contains(hosts, host)
}

// FetchFile returns one file of a repository files artifact, named by an
// oci:// file URL (see ParseFileURL), of at most limit bytes. A missing
// artifact or file is ErrNotFound, as a missing file is over HTTP.
func (f *Fetcher) FetchFile(ctx context.Context, u string, limit int64) ([]byte, error) {
	ref, file, err := ParseFileURL(u)
	if err != nil {
		return nil, err
	}
	repo, err := f.repository(ref)
	if err != nil {
		return nil, err
	}
	if plainHTTPFromContext(ctx, repo.Reference.Registry) {
		repo.PlainHTTP = true
	}
	desc, raw, err := repo.FetchReference(ctx, repo.Reference.Reference)
	if errors.Is(err, errdef.ErrNotFound) {
		return nil, fmt.Errorf("%s: %w", u, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", u, err)
	}
	defer func() { _ = raw.Close() }()
	if desc.Size > 4<<20 {
		return nil, fmt.Errorf("%s: manifest of %d bytes", ref, desc.Size)
	}
	mraw, err := content.ReadAll(raw, desc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ref, err)
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(mraw, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", ref, err)
	}
	for _, l := range m.Layers {
		if l.Annotations[ocispec.AnnotationTitle] != file {
			continue
		}
		if l.Size > limit {
			return nil, fmt.Errorf("%s: more than %d bytes", u, limit)
		}
		rc, err := repo.Blobs().Fetch(ctx, l)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", u, err)
		}
		defer func() { _ = rc.Close() }()
		// ReadAll checks the size and digest the manifest gives.
		return content.ReadAll(io.LimitReader(rc, limit+1), l)
	}
	return nil, fmt.Errorf("%s: %w", u, ErrNotFound)
}

// PushFiles publishes files, by path, as one repository files artifact at
// ref (oci://host/repository:tag). The tag moves to the new content: a
// repository's files change with every index it publishes.
func PushFiles(ctx context.Context, files map[string][]byte, ref string, opts PushOptions) (PushResult, error) {
	repo, err := opts.repository(ref)
	if err != nil {
		return PushResult{}, err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	type blob struct {
		d ocispec.Descriptor
		c []byte
	}
	blobs := []blob{{ocispec.DescriptorEmptyJSON, ocispec.DescriptorEmptyJSON.Data}}
	layers := make([]ocispec.Descriptor, 0, len(names))
	for _, n := range names {
		c := files[n]
		d := ocispec.Descriptor{
			MediaType: RepositoryFileMediaType, Digest: digest.FromBytes(c), Size: int64(len(c)),
			Annotations: map[string]string{ocispec.AnnotationTitle: n},
		}
		layers = append(layers, d)
		blobs = append(blobs, blob{d, c})
	}
	manifest := ocispec.Manifest{
		Versioned:    specs.Versioned{SchemaVersion: 2},
		MediaType:    ocispec.MediaTypeImageManifest,
		ArtifactType: RepositoryArtifactType,
		Config:       ocispec.DescriptorEmptyJSON,
		Layers:       layers,
	}
	if opts.Source != "" {
		manifest.Annotations = map[string]string{"org.opencontainers.image.source": opts.Source}
	}
	mraw, err := json.Marshal(manifest)
	if err != nil {
		return PushResult{}, err
	}
	for _, b := range blobs {
		d := b.d
		d.Annotations, d.Data = nil, nil
		if ok, err := repo.Exists(ctx, d); err == nil && ok {
			continue
		}
		if err := repo.Push(ctx, d, bytes.NewReader(b.c)); err != nil {
			return PushResult{}, fmt.Errorf("push %s: %w", b.d.Annotations[ocispec.AnnotationTitle], err)
		}
	}
	mdesc := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: digest.FromBytes(mraw), Size: int64(len(mraw))}
	if err := repo.PushReference(ctx, mdesc, bytes.NewReader(mraw), repo.Reference.Reference); err != nil {
		return PushResult{}, fmt.Errorf("push manifest: %w", err)
	}
	return PushResult{Digest: mdesc.Digest.String()}, nil
}
