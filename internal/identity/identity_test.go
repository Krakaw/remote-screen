package identity

import (
	"strings"
	"testing"
)

func TestName(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, dir)
	}
	hostname := Default()
	if Name() != hostname {
		t.Fatal("did not default to the hostname")
	}
	for in, want := range map[string]string{" Keith’s PC ": "Keiths-PC", "desk_2": "desk_2", "": hostname, strings.Repeat("a", 80): strings.Repeat("a", 63)} {
		if err := Set(in); err != nil || Name() != want {
			t.Errorf("%q became %q, want %q (%v)", in, Name(), want, err)
		}
	}
	if Set(hostname) != nil || Name() != hostname {
		t.Fatal("could not restore the default")
	}
	for _, bad := range []string{"a b", "a\n", "<b>", "é", strings.Repeat("a", 64)} {
		if Valid(bad) != "" {
			t.Errorf("accepted %q", bad)
		}
	}
}
