package model

import "testing"

func TestValidReadChunk(t *testing.T) {
	data := make([]byte, FileLimit+1)
	for _, tc := range []struct {
		name                    string
		revision                string
		fileSize, offset, count int64
		reportedSize            int64
		bytes                   int
		valid                   bool
	}{
		{"short read", "rev", 10, 2, 4, 10, 1, true},
		{"final bytes", "rev", 10, 8, 4, 10, 2, true},
		{"changed revision", "other", 10, 0, 4, 10, 4, false},
		{"changed size", "rev", 10, 0, 4, 11, 4, false},
		{"over requested count", "rev", 10, 0, 4, 10, 5, false},
		{"over remaining bytes", "rev", 10, 8, 4, 10, 3, false},
		{"default chunk limit", "rev", FileLimit + 1, 0, 0, FileLimit + 1, FileLimit + 1, false},
		{"premature EOF", "rev", 10, 8, 4, 10, 0, false},
		{"EOF", "rev", 10, 10, 4, 10, 0, true},
		{"empty file", "rev", 0, 0, 0, 0, 0, true},
		{"data at EOF", "rev", 10, 10, 4, 10, 1, false},
		{"changed revision at EOF", "other", 10, 10, 4, 10, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := FileRequest{Revision: "rev", Offset: tc.offset, Size: tc.count}

			result := FileResult{Revision: tc.revision, Size: tc.reportedSize, Data: data[:tc.bytes]}
			if got := result.ValidReadChunk(&request, tc.fileSize); got != tc.valid {
				t.Fatalf("ValidReadChunk = %t, want %t", got, tc.valid)
			}
		})
	}
}
