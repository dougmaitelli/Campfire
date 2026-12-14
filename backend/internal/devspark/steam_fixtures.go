//go:build !production

package devspark

import (
	"context"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

const mockSteamPublicBuild = 102
const mockValheimImage = "ghcr.io/dougmaitelli/campfire-images/runtime:latest"

func (inv fixtureInventory) seedSteamFixtures(ctx context.Context, tx *gorm.DB) error {
	ember := model.Ember{Schema: 2, ID: "mock-valheim-steamcmd", Name: "Valheim (SteamCMD) · Mock", Description: "Simulated SteamCMD installation and public build checks. No Steam connection or Docker required.", Images: map[string]string{"Ubuntu": mockValheimImage}, Installer: &model.Installer{Type: "steamcmd", AppID: 896660}, StartupMode: "direct", Startup: "./valheim_server.x86_64 -nographics -batchmode -port {{SERVER_PORT}} -savedir /home/container/.config/unity3d/IronGate/Valheim", WorkDir: "/home/container", User: "1000:1000", Stop: "^C", RequiredPorts: []model.RequiredPort{{Container: 2456, Protocol: model.NetworkUDP, Primary: true}}, SavedataPaths: []model.SavedataPath{{Path: ".config/unity3d/IronGate/Valheim", Required: true}}}
	if err := repository.NewEmberRepository(tx).Create(ctx, ember); err != nil {
		return err
	}

	for i, item := range []struct {
		id, name string
		build    uint64
	}{{"valheim-meadows", "Valheim Meadows", mockSteamPublicBuild - 1}, {"valheim-plains", "Valheim Plains", mockSteamPublicBuild}} {
		input := model.ServerConfiguration{Name: item.name, Description: "SteamCMD mock: send mock-steam outdated in the console to simulate an available game update.", SparkID: "mock-europe", EmberID: ember.ID, Image: mockValheimImage, CPULimit: 1, MemoryMB: 1024, DiskMB: 4096, Ports: []model.ServerPort{{BindIP: "0.0.0.0", HostPort: 25590 + i, ContainerPort: 2456, Protocol: model.NetworkUDP}}}

		server, err := seedConfigurationServer(ctx, tx, item.id, input)
		if err != nil {
			return err
		}

		deployment, err := model.NewDeployment(server.ID, server.ServerConfiguration, ember)
		if err != nil {
			return err
		}

		server.EmberHash = model.DeploymentHash(deployment)
		if err := repository.NewServerRepository(tx).Save(ctx, server, false); err != nil {
			return err
		}

		record := newRecord(server.SparkID, deployment)
		record.State = model.RuntimeStateRunning
		record.Files = mockDeploymentFiles(deployment)
		record.StartedAt = time.Now().Add(-time.Hour).Unix()
		record.ActiveRevision = model.ContainerRevision(deployment)
		record.SteamBuild = item.build

		record.Logs = timestampLog("[Mock Valheim] World is ready.")
		inv.volumes[record.ServerID] = &record
	}

	return nil
}
