//go:build !production

package devspark

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

func TestMigrationRollsBackReservedBackupMember(t *testing.T) {
	for _, tc := range []struct{ route, member string }{
		{"ordinary", model.BackupMetadataName}, {"pre-manifest", model.BackupMetadataName},
		{"published", model.BackupMetadataName}, {"frozen", model.BackupMetadataName},
		{"ordinary", ".campfire-upload-notes"}, {"frozen", "world/.campfire-archive-tmp/"},
		{"published", "world/.campfire-build-data/save"}, {"receipt only", ".campfire-upload-notes"},
	} {
		t.Run(tc.route+"/"+tc.member, func(t *testing.T) {
			route := tc.route
			db, root := legacyDB(t)
			ctx := t.Context()
			registerTestSparks(t, db.ORM(), "spark")

			record := newRecord("spark", deployment("spark", "world"))
			record.State = model.RuntimeStateStopped
			record.Files = fileTree{"live": "untouched"}

			b := backupRecord{ServerID: record.ServerID, Name: "full-copy.tar.gz", CreatedAt: time.Unix(1700000000, 0).UTC(), Options: model.BackupOptions{Mode: model.BackupModeFull}, Files: map[string]string{tc.member: "irreplaceable contents"}}
			if strings.HasSuffix(tc.member, "/") {
				b.Files[tc.member] = ""
			}

			if route == "pre-manifest" {
				b.Options = model.BackupOptions{}
			}

			corrected := b
			corrected.Files = map[string]string{"original-metadata": "irreplaceable contents"}
			frozen := func(b backupRecord) []byte {
				raw, err := json.Marshal(transferPayload{ID: "move", Runtime: record, Backups: []backupRecord{b}})
				if err != nil {
					t.Fatal(err)
				}

				return raw
			}
			receipt := func(id string, state model.JobState, raw []byte) transferRecord {
				sum := sha256.Sum256(raw)
				return transferRecord{ID: id, SparkID: record.SparkID, ServerID: record.ServerID, State: state, Size: int64(len(raw)), Digest: hex.EncodeToString(sum[:]), Data: raw}
			}

			var p transferRecord

			insertLegacyRows(t, db, &record)

			switch route {
			case "frozen":
				p = receipt("move", model.JobStateReady, frozen(b))
			case "receipt only":
				raw, err := devfixture.Archive(b.Files, b.CreatedAt)
				if err != nil {
					t.Fatal(err)
				}

				p = receipt("copy", model.JobStatePublished, raw)
				p.ArchiveFormat, p.ArchiveName = "backup", b.Name
			default:
				if err := db.ORM().Create(&b).Error; err != nil {
					t.Fatal(err)
				}

				if route == "published" {
					raw, err := backupArchive(corrected)
					if err != nil {
						t.Fatal(err)
					}

					p = receipt("copy", model.JobStatePublished, raw)
					p.ArchiveFormat, p.ArchiveName = "backup", b.Name
				}
			}

			if p.ID != "" {
				if err := db.ORM().Create(&p).Error; err != nil {
					t.Fatal(err)
				}
			}

			r, err := Open(ctx, db.ORM(), Options{Directory: root})
			if err == nil {
				r.Close()
				t.Fatal("accepted lossy migration")
			}

			if !strings.Contains(err.Error(), b.ServerID+"/"+b.Name) || !strings.Contains(err.Error(), tc.member) {
				t.Fatalf("unactionable error: %v", err)
			}

			if route == "frozen" || route == "receipt only" {
				var old transferRecord
				if err := db.ORM().Take(&old, "id = ?", p.ID).Error; err != nil {
					t.Fatal(err)
				}

				if string(old.Data) != string(p.Data) || old.Digest != p.Digest {
					t.Fatal("original frozen export changed")
				}

				if route == "frozen" {
					p = receipt(p.ID, p.State, frozen(corrected))
				} else {
					raw, err := backupArchive(corrected)
					if err != nil {
						t.Fatal(err)
					}

					p = receipt(p.ID, p.State, raw)
					p.ArchiveFormat, p.ArchiveName = "backup", b.Name
				}

				if err := db.ORM().Save(&p).Error; err != nil {
					t.Fatal(err)
				}
			} else {
				var old backupRecord
				if err := db.ORM().Take(&old, "server_id = ? AND name = ?", b.ServerID, b.Name).Error; err != nil {
					t.Fatal(err)
				}

				if !maps.Equal(old.Files, b.Files) || old.Archive != nil {
					t.Fatal("original backup changed")
				}

				if err := db.ORM().Save(&corrected).Error; err != nil {
					t.Fatal(err)
				}
			}

			r, err = Open(ctx, db.ORM(), Options{Directory: root})
			if err != nil {
				t.Fatalf("corrected retry: %v", err)
			}
			defer r.Close()

			if db.ORM().Migrator().HasTable(&backupRecord{}) {
				t.Fatal("corrected migration did not commit")
			}
		})
	}
}
