package protocol

import (
	"slices"
	"testing"

	"campfire/internal/shared/model"
)

func TestArchiveFormatsUseFileManagement(t *testing.T) {
	for _, tt := range []struct {
		operation model.FileOperation
		name      string
	}{
		{model.FileOperationCompress, "save.zip"},
		{model.FileOperationCompress, "save.tgz"},
		{model.FileOperationExtract, "save.tar.xz"},
		{model.FileOperationExtract, "save.tar.zst"},
	} {
		request := model.FileRequest{Operation: tt.operation, Path: tt.name, Destination: tt.name}
		if got := RequiredCapabilities(Command{Name: ServerFiles, Files: &request}); !slices.Equal(got, []string{CapabilityFiles}) {
			t.Errorf("%s %s requires %v", tt.operation, tt.name, got)
		}
	}
}
