package skills

import (
	"embed"
	"io/fs"
	"slices"
)

//go:embed all:working-methods all:product-pipeline
var bundleFiles embed.FS

var offeredBundles = []string{"working-methods", "product-pipeline"}

var executableFiles = []string{}

func OfferedBundles() []string { return append([]string(nil), offeredBundles...) }

func BundleFiles() fs.FS { return bundleFiles }

func Executable(name string) bool { return slices.Contains(executableFiles, name) }
