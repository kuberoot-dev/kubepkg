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

package backend

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeSchema(t *testing.T, schema string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "values.schema.json"), []byte(schema), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAcceptedBySchemaDropsKeysAClosedSchemaRefuses(t *testing.T) {
	dir := writeSchema(t, `{"additionalProperties": false, "properties": {"replicas": {}}, "patternProperties": {"^x-": {}}}`)
	got, err := AcceptedBySchema(map[string]any{"replicas": 1, "x-extra": true, "cluster": "other chart"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"replicas": 1, "x-extra": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAcceptedBySchemaReportsABrokenSchema(t *testing.T) {
	dir := writeSchema(t, `{"additionalProperties": false,`)
	_, err := AcceptedBySchema(map[string]any{"replicas": 1}, dir)
	if err == nil || !strings.Contains(err.Error(), "values.schema.json") {
		t.Fatalf("err = %v, want an error naming values.schema.json", err)
	}
}
