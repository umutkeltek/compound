package home

import (
	"archive/tar"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestLaw_ArchiveHeader_KeepsNumericMetadataWithoutAccountNames(t *testing.T) {
	rng, trials := hmlawTrials(t, 90)
	for i := range trials {
		mode := []int64{0, 0o600, 0o755, 0o4755, 0o2750, 0o1777}[i%6]
		uid, gid := rng.IntN(65536), rng.IntN(65536)
		if i < 4 {
			uid, gid = i/2, i%2
		}
		stamp := time.Unix(int64(rng.IntN(8192)), int64(rng.IntN(8192)))
		input := tar.Header{
			Name: fmt.Sprintf("file-%d", i), Typeflag: tar.TypeReg, Mode: mode, Size: rng.Int64N(64),
			Uid: uid, Gid: gid, Uname: "fixture-user", Gname: "fixture-group",
			ModTime: stamp, AccessTime: stamp.Add(time.Second), ChangeTime: stamp.Add(2 * time.Second),
		}
		want := input
		want.Uname, want.Gname = "", ""
		for _, names := range [][2]string{{"", ""}, {"fixture-user", "fixture-group"}, {" A ", " a/ "}} {
			input.Uname, input.Gname = names[0], names[1]
			got, err := archiveFileInfoHeader(input.FileInfo(), "")
			if err != nil || !reflect.DeepEqual(got, &want) {
				hmlawFail(t, i, "names=%q header=%+v err=%v, want %+v", names, got, err, want)
			}
		}
	}
}
