// Package rolefiles carries the built-in roles inside the server binary.
package rolefiles

import "embed"

//go:embed tools.yaml */role.yaml */skills/*/SKILL.md
var FS embed.FS
