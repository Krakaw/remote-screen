// Package identity holds the name this computer shows to others. Names are
// labels chosen by whoever runs the app, never credentials.
package identity

import (
	"errors"
	"os"
	"strings"

	"remote-screen/internal/privatefile"
)

// Released apps drop LAN announcements with any other characters or length.
const limit = 63

func allowed(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}

// Valid returns a name received from another computer, or "" if malformed.
func Valid(s string) string {
	if Clean(s) != s {
		return ""
	}
	return s
}

// Clean turns typed text into a valid name.
func Clean(s string) string {
	s = strings.Map(func(c rune) rune {
		if c == ' ' {
			return '-'
		}
		if !allowed(c) {
			return -1
		}
		return c
	}, s)
	return s[:min(len(s), limit)]
}

func Default() string {
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	return Clean(name)
}

func path() (string, error) { return privatefile.Path("Remote Screen", "name") }

func Name() string {
	if p, err := path(); err == nil {
		if data, err := privatefile.Read(p); err == nil {
			if name := Valid(string(data)); name != "" {
				return name
			}
		}
	}
	return Default()
}

// Set saves a name. Clearing it follows the hostname again.
func Set(name string) error {
	name = Clean(strings.TrimSpace(name))
	if name == Name() {
		return nil
	}
	p, err := path()
	if err != nil {
		return err
	}
	if name != "" && name != Default() {
		return privatefile.Write(p, []byte(name))
	}
	if err := os.Remove(p); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Label combines a name with the address it was seen at.
func Label(name, address string) string {
	if name == "" {
		return address
	}
	return name + " · " + address
}
