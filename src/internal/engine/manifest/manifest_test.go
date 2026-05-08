package manifest

import "testing"

func TestEncodePrefixKey(t *testing.T) {
	cases := map[string]string{
		"":      RootKey,
		"arch/": "arch",
		"arch":  "arch",
		"a/b/":  "a_sb",
		"a_b/":  "a_ub",
		"a/_/b": "a_s_u_sb",
	}
	for in, want := range cases {
		if got := EncodePrefixKey(in); got != want {
			t.Fatalf("EncodePrefixKey(%q)=%q want %q", in, got, want)
		}
	}
}

func TestDecodePrefixKey(t *testing.T) {
	cases := map[string]string{
		RootKey:    "",
		"arch":     "arch",
		"a_sb":     "a/b",
		"a_ub":     "a_b",
		"a_s_u_sb": "a/_/b",
	}
	for in, want := range cases {
		got, err := DecodePrefixKey(in)
		if err != nil {
			t.Fatalf("DecodePrefixKey(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("DecodePrefixKey(%q)=%q want %q", in, got, want)
		}
	}
	if _, err := DecodePrefixKey("bad_x"); err == nil {
		t.Fatalf("expected error for bad escape")
	}
	if _, err := DecodePrefixKey("trailing_"); err == nil {
		t.Fatalf("expected error for trailing underscore")
	}
}

func TestPathMatchesPrefix(t *testing.T) {
	cases := []struct {
		path, prefix string
		match        bool
	}{
		{"spec/foo", "spec", true},
		{"spec/foo", "", true},
		{"specs/foo", "spec", false},
		{"spec", "spec", true},
		{"spec/foo/bar", "spec/foo", true},
	}
	for _, tc := range cases {
		if got := pathMatchesPrefix(tc.path, tc.prefix); got != tc.match {
			t.Fatalf("pathMatchesPrefix(%q,%q)=%v want %v", tc.path, tc.prefix, got, tc.match)
		}
	}
}
