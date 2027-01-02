package privatefile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestCreateAndReplace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	path := filepath.Join(dir, "identity")
	var wg sync.WaitGroup
	created := make(chan byte, 10)
	for i := range cap(created) {
		wg.Go(func() {
			if err := Create(path, []byte{byte(i)}); err == nil {
				created <- byte(i)
			} else if !errors.Is(err, os.ErrExist) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(created) != 1 {
		t.Fatal("expected a single new identity")
	}
	if data, err := Read(path); err != nil || len(data) != 1 || data[0] != <-created {
		t.Fatal("incorrect initial credential")
	}
	if err := Write(path, []byte("updated")); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, make([]byte, limit+1)); err == nil {
		t.Fatal("oversize write accepted")
	}
	if data, err := Read(path); err != nil || string(data) != "updated" {
		t.Fatal("failed update damaged the existing credential")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("left temporary copies")
	}
	if runtime.GOOS != "windows" {
		link := path + ".link"
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(link); err == nil {
			t.Fatal("followed a symlink")
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(path); err == nil {
			t.Fatal("accepted a publicly readable credential")
		}
	}
}
