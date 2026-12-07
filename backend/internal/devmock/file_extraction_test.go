//go:build !production

package devmock

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
)

func TestSimulatedExtractionReportsItsLimitation(t *testing.T) {
	db, err := database.Open(t.Context(), filepath.Join(t.TempDir(), "mock.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	r := &Runtime{db: db.ORM()}
	if err := r.db.AutoMigrate(&runtimeRecord{}); err != nil {
		t.Fatal(err)
	}

	if err := r.db.Create(&runtimeRecord{ServerID: "game", SparkID: "node"}).Error; err != nil {
		t.Fatal(err)
	}

	for _, op := range []model.FileOperation{model.FileOperationExtract, model.FileOperationExtractStart, model.FileOperationExtractResolve, model.FileOperationExtractStatus, model.FileOperationExtractCancel} {
		_, err := r.Files(t.Context(), "node", model.FileRequest{ServerID: "game", Operation: op})

		var failure *model.FileError
		if !errors.As(err, &failure) || failure.Code != model.FileUnsupportedCapability || !strings.Contains(failure.Message, "not simulated") {
			t.Fatalf("%s: %v", op, err)
		}
	}
}
