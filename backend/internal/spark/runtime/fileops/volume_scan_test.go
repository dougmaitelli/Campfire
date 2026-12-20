package fileops

import (
	"os"
	"runtime"
	"testing"
)

// Exercise a real mount boundary without requiring mount privileges.
func TestVolumeSizeWalkExcludesNestedMount(t *testing.T) {
	root, err := os.Open("/")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	rootMount, err := fileMountID(root)
	if err != nil {
		t.Fatal(err)
	}

	mount := "proc"
	cases := []struct{ name, legacyMount string }{{"kernel", ""}, {"legacy", rootMount}}

	if runtime.GOOS == "darwin" {
		mount = "dev"
		cases = cases[:1]
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := volumeSizeWalk{root: root, legacyMount: tc.legacyMount}

			child, err := w.entry(root, mount)
			if err != nil {
				t.Fatal(err)
			}

			if child != nil {
				_ = child.Close()

				t.Fatalf("included /%s in the root volume", mount)
			}
		})
	}
}
