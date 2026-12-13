//go:build !production

package devspark

import (
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

func mockMinecraftVariables() []model.Variable { return devfixture.MinecraftVariables() }
