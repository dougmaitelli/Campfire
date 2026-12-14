//go:build !production

package devspark

import (
	"context"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func mockLogAlerts() []model.LogAlert {
	return []model.LogAlert{{
		Title: "Minecraft EULA requires acceptance", Message: "Read Minecraft's EULA. If you agree, set eula=true in eula.txt, save it, and start the server again.",
		Severity: model.LogError, Phase: model.LogRuntime,
		Any:    []model.LogMatch{{Value: "You need to agree to the EULA", IgnoreCase: true}},
		Action: &model.LogAlertAction{Type: model.LogOpenFile, Path: "eula.txt"},
	}}
}

func withMockLogAlerts(existing []model.LogAlert) []model.LogAlert {
	for _, rule := range mockLogAlerts() {
		found := false
		for _, old := range existing {
			found = found || old.Key() == rule.Key()
		}

		if !found {
			existing = append(existing, rule)
		}
	}

	return existing
}

func (inv fixtureInventory) seedLogAlertFixture(ctx context.Context, tx *gorm.DB) error {
	servers := repository.NewServerRepository(tx)

	server, err := servers.Get(ctx, "creative")
	if err != nil {
		return err
	}

	embers := repository.NewEmberRepository(tx)

	ember, err := embers.Get(ctx, server.EmberID)
	if err != nil {
		return err
	}

	before, err := model.NewDeployment(server.ID, server.ServerConfiguration, ember)
	wasCurrent := err == nil && server.EmberHash == model.DeploymentHash(before)
	ember.LogAlerts = withMockLogAlerts(ember.LogAlerts)

	if err := embers.Replace(ctx, ember); err != nil {
		return err
	}

	if wasCurrent {
		before.Ember.LogAlerts = ember.LogAlerts
		if err := tx.Model(&database.Server{}).Where("id = ?", server.ID).Update("ember_hash", model.DeploymentHash(before)).Error; err != nil {
			return err
		}
	}

	record := inv.volumes[server.ID]

	record.Deployment.Ember.LogAlerts = withMockLogAlerts(record.Deployment.Ember.LogAlerts)

	record.Logs += timestampLog("\x1b[31mYou need to agree to the EULA in order to run the server. Go to eula.txt for more info.\x1b[0m\n")

	return nil
}
