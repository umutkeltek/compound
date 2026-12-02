package skills

import (
	"embed"
	"io/fs"
	"slices"
)

// The all: prefix keeps files whose names start with . or _; a plain directory pattern drops them.
//
//go:embed all:working-methods all:product-pipeline
var bundleFiles embed.FS

var offeredBundles = []string{"working-methods", "product-pipeline"}

// executableFiles lists the bundle files that carry an execute bit on disk; go:embed keeps no file
// modes, so this list keeps them. TestExecutableFilesMatchTheModesOnDisk holds it true.
var executableFiles = []string{}

func OfferedBundles() []string { return append([]string(nil), offeredBundles...) }

func BundleFiles() fs.FS { return bundleFiles }

// Executable says whether the bundle file name (for example "working-methods/x/run.sh") is executable.
func Executable(name string) bool { return slices.Contains(executableFiles, name) }
