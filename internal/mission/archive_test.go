package mission

import "testing"

func TestEntryName(t *testing.T) {
	for in, want := range map[string]string{
		"plan.zip":                   "plan.zip",
		`..\..\Startup\x.exe`:        "x.exe",
		"../../etc/passwd":           "passwd",
		"C:evil.exe":                 "C_evil.exe",
		"..":                         "file",
		"":                           "file",
		"dir/sub/Mission Pack 2.zip": "Mission Pack 2.zip",
	} {
		if got := entryName(in); got != want {
			t.Errorf("entryName(%q) = %q, want %q", in, got, want)
		}
	}
}
