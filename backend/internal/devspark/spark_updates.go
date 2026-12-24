//go:build !production

package devspark

import (
	"context"
	"errors"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/shared/sparkrelease"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type sparkClientRecord struct {
	SparkID              string `gorm:"primaryKey"`
	Version              string
	ConfigurationBlocked bool `gorm:"not null;default:false"`
}

func seedSparkClients(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&[]sparkClientRecord{
		{SparkID: "mock-europe", Version: "v1.0.0"},
		{SparkID: "mock-america", Version: fixtureSparkVersion},
		{SparkID: "mock-offline", Version: "v1.0.0"},
	}).Error
}

const fixtureSparkVersion = "v1.1.0"

// Feature negotiation also runs inside panel transactions. Never acquire a
// second SQLite connection to look up metadata for an already connected peer.
func (r *Runtime) loadSparkRegistrations(ctx context.Context) error {
	var rows []struct {
		ID, Version string
		Disabled    bool
	}
	if err := r.db.WithContext(ctx).Model(&database.Spark{}).
		Select("sparks.id, sparks.disabled, COALESCE(NULLIF(spark_client_records.version, ''), 'mock-dev') AS version").
		Joins("LEFT JOIN spark_client_records ON spark_client_records.spark_id = sparks.id").
		Scan(&rows).Error; err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.ctx.Err(); err != nil {
		return err
	}

	// Open and fixture bootstrap run before the panel starts serving.
	for _, row := range rows {
		if r.nodes[row.ID] == nil {
			r.nodes[row.ID] = &node{version: row.Version, disabled: row.Disabled}
		}
	}

	return nil
}

// LatestSparkVersion replaces the external release feed, not Spark dispatch.
func (*Runtime) LatestSparkVersion(ctx context.Context) (string, error) {
	return fixtureSparkVersion, ctx.Err()
}

// PruneSpark removes unused container resources from the development node.
func (r *Runtime) PruneSpark(ctx context.Context, id string) (model.PruneResult, error) {
	result, err := r.dispatch(ctx, id, protocol.Command{Name: protocol.PruneSpark})
	return rpc.Prune(result, err)
}

// ReinstallSpark requests a fixture build even if the node already reports that version.
func (r *Runtime) ReinstallSpark(ctx context.Context, id, version string) error {
	result, err := r.dispatch(ctx, id, protocol.Command{Name: protocol.ReinstallSpark, SparkVersion: version})
	return rpc.Reinstall(result, err, version)
}

// UpdateSpark asks the node to install a newer fixture release.
func (r *Runtime) UpdateSpark(ctx context.Context, id, version string) error {
	result, err := r.dispatch(ctx, id, protocol.Command{Name: protocol.UpdateSpark, SparkVersion: version})
	return rpc.Update(result, err, version)
}

// The isolated agent updates its reported build, never the running executable.
func (r *Runtime) installSparkUpdate(ctx context.Context, n *node, id, version string, reinstall bool) (string, error) {
	r.mu.Lock()
	current := n.version
	r.mu.Unlock()

	if version != fixtureSparkVersion || (!reinstall && !sparkrelease.Newer(current, version)) {
		return "", errors.New("requested build is not an available fixture release")
	}

	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "spark_id"}}, DoUpdates: clause.AssignmentColumns([]string{"version"}),
	}).Create(&sparkClientRecord{SparkID: id, Version: version}).Error; err != nil {
		return "", err
	}

	r.mu.Lock()
	n.version = version
	// Replacing the agent drops its clients, not the host's game processes.
	// Retire this transport before acknowledging even a same-version install.
	if !n.disabled {
		n.disconnect()
		n.transport, n.disconnect = context.WithCancel(n.ctx)
	}
	r.mu.Unlock()

	return "", nil
}
