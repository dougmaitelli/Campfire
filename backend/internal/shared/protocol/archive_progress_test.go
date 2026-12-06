package protocol

import (
	"campfire/internal/shared/model"
	"slices"
	"testing"
)

func TestObservableArchivesUseFileManagement(t *testing.T) {
	for _, operation := range []model.FileOperation{model.FileOperationCompressStart, model.FileOperationCompressStatus, model.FileOperationCompressCancel, model.FileOperationExtractStart, model.FileOperationExtractStatus, model.FileOperationExtractCancel} {
		command := Command{Name: ServerFiles, Files: &model.FileRequest{Operation: operation, Extraction: &model.ExtractionRequest{Fresh: true}}}

		required := RequiredCapabilities(command)
		if !slices.Equal(required, []string{CapabilityFiles}) {
			t.Fatal(operation, required)
		}

		if err := Require([]string{"server.files.v1"}, required...); err == nil {
			t.Fatal("old Spark accepted observable archive protocol", operation)
		}
	}
}
