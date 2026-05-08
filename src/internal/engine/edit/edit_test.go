package edit

import (
	"reflect"
	"testing"
)

func TestParsePointer(t *testing.T) {
	cases := []struct {
		in   string
		want []string
		err  bool
	}{
		{in: "", want: nil},
		{in: "/foo", want: []string{"foo"}},
		{in: "/foo/bar", want: []string{"foo", "bar"}},
		{in: "/a~1b", want: []string{"a/b"}},
		{in: "/a~0b", want: []string{"a~b"}},
		{in: "foo", err: true},
	}
	for _, tc := range cases {
		got, err := ParsePointer(tc.in)
		if tc.err {
			if err == nil {
				t.Fatalf("expected error for %q", tc.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("unexpected error for %q: %v", tc.in, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("ParsePointer(%q)=%v want %v", tc.in, got, tc.want)
		}
	}
}

func TestProject(t *testing.T) {
	doc := map[string]any{
		"id":    "x",
		"path":  "spec/foo",
		"rev":   "3",
		"title": "hello",
		"meta":  map[string]any{"tags": []any{"a", "b"}, "extra": 7.0},
	}
	out, err := Project(doc, []string{"/title", "/meta/tags"}, []string{"id", "path", "rev"})
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	if out["title"] != "hello" {
		t.Fatalf("missing title: %#v", out)
	}
	meta, ok := out["meta"].(map[string]any)
	if !ok {
		t.Fatalf("missing meta: %#v", out)
	}
	if !reflect.DeepEqual(meta["tags"], []any{"a", "b"}) {
		t.Fatalf("tags wrong: %#v", meta["tags"])
	}
	if _, present := meta["extra"]; present {
		t.Fatalf("non-projected field included: %#v", meta)
	}
	for _, key := range []string{"id", "path", "rev"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("system field %q missing", key)
		}
	}
}

func TestProjectMissingPointers(t *testing.T) {
	doc := map[string]any{"id": "x", "path": "p", "rev": "1"}
	out, err := Project(doc, []string{"/missing"}, []string{"id", "path", "rev"})
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	if _, present := out["missing"]; present {
		t.Fatalf("unexpected missing key in result: %#v", out)
	}
}

func TestApplyMergePatch(t *testing.T) {
	target := map[string]any{
		"a": 1.0,
		"b": map[string]any{"c": 2.0, "d": 3.0},
		"k": []any{"x"},
	}
	patch := map[string]any{
		"b": map[string]any{"d": nil, "e": 4.0},
		"k": []any{"y", "z"},
		"f": 5.0,
	}
	got := ApplyMergePatch(target, patch).(map[string]any)
	want := map[string]any{
		"a": 1.0,
		"b": map[string]any{"c": 2.0, "e": 4.0},
		"k": []any{"y", "z"},
		"f": 5.0,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merge patch mismatch:\n got=%#v\nwant=%#v", got, want)
	}
}

func TestMergePatchTouchesKeys(t *testing.T) {
	if k, ok := MergePatchTouchesKeys(map[string]any{"id": "x"}, []string{"id"}); !ok || k != "id" {
		t.Fatalf("expected touch on 'id', got %q ok=%v", k, ok)
	}
	if _, ok := MergePatchTouchesKeys(map[string]any{"a": 1}, []string{"id"}); ok {
		t.Fatalf("did not expect touch")
	}
}
