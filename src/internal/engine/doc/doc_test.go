package doc

import (
	"strings"
	"testing"
)

func TestNormalizePath(t *testing.T) {
	cases := []struct {
		in       string
		want     string
		wantErr  bool
		errSubst string
	}{
		{in: "spec/spec-001", want: "spec/spec-001"},
		{in: "/spec/spec-001", want: "spec/spec-001"},
		{in: "a/b/c", want: "a/b/c"},
		{in: "spec//bad", wantErr: true, errSubst: "empty segment"},
		{in: "spec/./bad", wantErr: true, errSubst: "'.' and '..'"},
		{in: "../escape", wantErr: true, errSubst: "'.' and '..'"},
		{in: "trailing/", wantErr: true, errSubst: "trailing slash"},
		{in: "", wantErr: true, errSubst: "empty"},
		{in: "/", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := NormalizePath(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				if tc.errSubst != "" && !strings.Contains(err.Error(), tc.errSubst) {
					t.Fatalf("expected error containing %q, got %q", tc.errSubst, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("NormalizePath(%q)=%q want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizePrefix(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		{in: "", want: ""},
		{in: "spec/", want: "spec"},
		{in: "/spec/", want: "spec"},
		{in: "a/b/", want: "a/b"},
		{in: "/", want: ""},
		{in: "a//b", err: true},
		{in: "a/./b", err: true},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := NormalizePrefix(tc.in)
			if tc.err {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("NormalizePrefix(%q)=%q want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestIncrementRev(t *testing.T) {
	cases := map[string]string{"1": "2", "12": "13", "0": "1"}
	for in, want := range cases {
		got, err := IncrementRev(in)
		if err != nil {
			t.Fatalf("IncrementRev(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("IncrementRev(%q)=%q want %q", in, got, want)
		}
	}
	if _, err := IncrementRev("not-a-number"); err == nil {
		t.Fatalf("expected error for non-numeric rev")
	}
}

func TestNewIDFormat(t *testing.T) {
	id, err := NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}
	if len(id) != 36 {
		t.Fatalf("id length = %d, want 36 (got %q)", len(id), id)
	}
	if id[14] != '7' {
		t.Fatalf("expected version 7 nibble, got %q", id[14])
	}
	if v := id[19]; v != '8' && v != '9' && v != 'a' && v != 'b' {
		t.Fatalf("expected variant nibble in 8/9/a/b, got %q (%q)", v, id)
	}
}

func TestSystemFieldClassification(t *testing.T) {
	if !IsSystemField(FieldID) || !IsSystemField(FieldRev) {
		t.Fatalf("system fields misclassified")
	}
	if IsSystemField(FieldSchema) {
		t.Fatalf("$schema is not a system field")
	}
	if !IsImmutableSystemField(FieldID) || IsImmutableSystemField(FieldRev) {
		t.Fatalf("immutable system field classification wrong")
	}
}
