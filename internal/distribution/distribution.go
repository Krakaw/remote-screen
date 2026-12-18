// Package distribution assembles the same portable ZIPs at release time
// and on an installed host. A package contains its runnable app plus the
// other two platforms' compressed files, without recursive copies of itself.
package distribution

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const MacContents = "Remote Screen.app/Contents/"

type Target struct {
	OS, Name string
	Files    []string
}

var Targets = []Target{
	{"darwin", "remote-screen-macos.zip", []string{
		MacContents + "MacOS/remote-screen", MacContents + "Info.plist",
		MacContents + "Resources/app.icns", MacContents + "_CodeSignature/CodeResources",
	}},
	{"windows", "remote-screen-windows-x64.zip", []string{"remote-screen-windows-x64.exe"}},
	{"linux", "remote-screen-linux-x64.zip", []string{"remote-screen-linux-x64"}},
}

func (t Target) Assets() string {
	if t.OS == "darwin" {
		return MacContents + "Resources/Downloads/"
	}
	return "Downloads/"
}

// The .pack files are internal parts, not runnable downloads.
func (t Target) Part() string { return strings.TrimSuffix(t.Name, ".zip") + ".pack" }

type Parts map[string][]byte

func put(z *zip.Writer, name string, mode fs.FileMode, method uint16, r io.Reader) error {
	// A valid, fixed ZIP timestamp keeps rebuilt packages byte-identical.
	h := &zip.FileHeader{Name: name, Method: method, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
	h.SetMode(mode)
	w, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// Core reads a fixed list of build products only. User settings, local
// certificates, third-party DLLs and other neighboring files stay private.
func Core(t Target, root string) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i, name := range t.Files {
		f, err := OpenFile(root, strings.TrimPrefix(name, MacContents))
		if err != nil {
			return nil, err
		}
		mode := fs.FileMode(0644)
		if i == 0 {
			mode = 0755
		}
		err = put(z, name, mode, zip.Deflate, f)
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func OpenFile(root, name string) (*os.File, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	path := filepath.FromSlash(name)
	st, err := dir.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 128<<20 {
		return nil, errors.New("invalid release file")
	}
	return dir.Open(path)
}

// Load recovers all three parts from an extracted package. The macOS
// signature seals the two other platforms' parts inside the app bundle.
func Load(t Target, root string) (Parts, error) {
	parts := Parts{}
	for _, other := range Targets {
		if other.OS == t.OS {
			continue
		}
		f, err := OpenFile(root, strings.TrimPrefix(t.Assets(), MacContents)+other.Part())
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		parts[other.OS] = data
	}
	data, err := Core(t, root)
	if err != nil {
		return nil, err
	}
	parts[t.OS] = data
	return parts, nil
}

// Archive copies already-compressed entries, preserving executable bits and
// the signed macOS resources. Never trust file names from an input ZIP.
func (parts Parts) Archive(t Target, docs fs.FS) ([]byte, error) {
	var b bytes.Buffer
	total := 64 << 10
	for _, part := range parts {
		total += len(part)
	}
	b.Grow(total)
	z := zip.NewWriter(&b)
	data := parts[t.OS]
	src, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(src.File) != len(t.Files) {
		return nil, errors.New("unexpected release contents")
	}
	for i, f := range src.File {
		if f.Name != t.Files[i] || !f.Mode().IsRegular() || f.UncompressedSize64 > 128<<20 {
			return nil, fmt.Errorf("invalid %s release contents", t.OS)
		}
		if err := z.Copy(f); err != nil {
			return nil, err
		}
	}
	for _, other := range Targets {
		if other.OS == t.OS {
			continue
		}
		if len(parts[other.OS]) == 0 {
			return nil, errors.New("missing release part")
		}
		if err := put(z, t.Assets()+other.Part(), 0644, zip.Store, bytes.NewReader(parts[other.OS])); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"README.md", "VIEWER.md", "THIRD_PARTY_NOTICES.txt"} {
		doc, err := fs.ReadFile(docs, name)
		if err != nil {
			return nil, err
		}
		if err := put(z, name, 0644, zip.Deflate, bytes.NewReader(doc)); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
