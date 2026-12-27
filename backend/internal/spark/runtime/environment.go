package runtime

import (
	"strconv"

	"campfire/internal/shared/model"
)

func environment(d model.Deployment) map[string]string {
	env := model.BuiltinEnvironment()
	for key, value := range d.Configuration.Variables {
		env[key] = value
	}

	if d.Configuration.ServerPort != nil {
		env["SERVER_PORT"] = ""
		if *d.Configuration.ServerPort != 0 {
			env["SERVER_PORT"] = strconv.Itoa(*d.Configuration.ServerPort)
		}
	} else if len(d.Configuration.Ports) > 0 {
		// Compatibility for deployed snapshots and explicitly unreviewed schema-1 Embers.
		env["SERVER_PORT"] = strconv.Itoa(d.Configuration.Ports[0].ContainerPort)
	}

	env["SERVER_IP"] = "0.0.0.0"
	env["SERVER_MEMORY"] = strconv.FormatInt(d.Configuration.MemoryMB, 10)
	env["SERVER_CPU"] = strconv.FormatFloat(d.Configuration.CPULimit*100, 'f', -1, 64)
	env["SERVER_THREADS"] = ""
	env["SERVER_DISK"] = strconv.FormatInt(d.Configuration.DiskMB, 10)
	env["SERVER_SWAP"] = "0"

	return env
}
