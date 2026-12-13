package fileops

import (
	"os"
	"testing"
)

// Exercise both lookup paths without requiring CAP_SYS_ADMIN for a bind mount.
func TestVolumeSizeWalkExcludesProcMount(t *testing.T) {
	root, err := os.Open("/")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	rootMount, err := fileMountID(root)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, legacyMount string }{{"kernel", ""}, {"legacy", rootMount}} {
		t.Run(tc.name, func(t *testing.T) {
			w := volumeSizeWalk{root: root, legacyMount: tc.legacyMount}

			child, err := w.entry(root, "proc")
			if err != nil {
				t.Fatal(err)
			}

			if child != nil {
				_ = child.Close()

				t.Fatal("included procfs in the root volume")
			}
		})
	}
}
