package skills

import (
	"embed"
	"io/fs"
)

//go:embed working-methods product-pipeline
var bundleFiles embed.FS

var offeredBundles = []string{"working-methods", "product-pipeline"}

func OfferedBundles() []string { return append([]string(nil), offeredBundles...) }

func BundleFiles() fs.FS { return bundleFiles }
