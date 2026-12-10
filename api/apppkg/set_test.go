package apppkg_test

import (
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/apppkg"
)

func TestASetFolderIsAFileNameOfItsOwn(t *testing.T) {
	taken := map[string]bool{}
	cases := []struct{ key, want string }{
		{"onboarding", "onboarding"},
		{"Onboarding", "onboarding-2"},
		{"../etc/passwd", "etc-passwd"},
		{"Müll & Abfall", "m-ll---abfall"},
		{"///", "application"},
		{"", "application-2"},
	}
	for _, c := range cases {
		if got := apppkg.Folder(c.key, taken); got != c.want {
			t.Errorf("Folder(%q) = %q, want %q", c.key, got, c.want)
		}
	}
}

func TestASetManifestIsHeldToItsFolders(t *testing.T) {
	set, err := apppkg.ReadSet([]byte(`{"formatVersion":1,"packages":[{"path":"a","key":"a","name":"A"},{"path":"b","key":"b","name":"B"}]}`))
	if err != nil || len(set.Packages) != 2 || set.Packages[1].Name != "B" {
		t.Fatalf("ReadSet = %+v, %v", set, err)
	}
	refused := map[string]string{
		`{`: "atlas-packages.json",
		`{"formatVersion":2,"packages":[{"path":"a"}]}`:              "format version 2",
		`{"formatVersion":1,"packages":[]}`:                          "names no package",
		`{"formatVersion":1,"packages":[{"path":"../a"}]}`:           "directly under the set",
		`{"formatVersion":1,"packages":[{"path":"a/b"}]}`:            "directly under the set",
		`{"formatVersion":1,"packages":[{"path":"."}]}`:              "directly under the set",
		`{"formatVersion":1,"packages":[{"path":""}]}`:               "directly under the set",
		`{"formatVersion":1,"packages":[{"path":"a"},{"path":"a"}]}`: "twice",
	}
	for raw, want := range refused {
		if _, err := apppkg.ReadSet([]byte(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ReadSet(%s) = %v, want an error naming %q", raw, err, want)
		}
	}
}
