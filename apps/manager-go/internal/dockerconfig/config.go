// Package dockerconfig loads the Docker CLI credentials shared by image pulls and builds.
package dockerconfig

import (
	"io"

	"github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/config/configfile"
)

// Load reads config.json, honoring DOCKER_CONFIG and credential helpers.
func Load() *configfile.ConfigFile {
	return config.LoadDefaultConfigFile(io.Discard)
}
