// Command package prepares the cross-platform download assets before macOS
// signing, then creates the three distributable archives after signing.
package main

import (
	"log"
	"os"
	"path/filepath"

	"remote-screen/internal/distribution"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: package prepare|assemble STAGE")
	}
	stage := os.Args[2]
	mac := distribution.Targets[0]
	switch os.Args[1] {
	case "prepare":
		dir := filepath.Join(stage, mac.Assets())
		check(os.MkdirAll(dir, 0755))
		for _, t := range distribution.Targets {
			if t.OS == mac.OS {
				continue
			}
			data, err := distribution.Core(t, stage)
			check(err)
			check(os.WriteFile(filepath.Join(dir, t.Part()), data, 0644))
		}
	case "assemble":
		parts, err := distribution.Load(mac, filepath.Join(stage, distribution.MacContents))
		check(err)
		for _, t := range distribution.Targets {
			data, err := parts.Archive(t, os.DirFS(stage))
			check(err)
			check(os.WriteFile(filepath.Join(stage, t.Name), data, 0644))
		}
	default:
		log.Fatal("unknown packaging step")
	}
}
