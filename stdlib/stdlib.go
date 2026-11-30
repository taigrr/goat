// Package stdlib embeds the TLA+ library modules the checker resolves when a specification
// extends or instantiates a module that is not next to it: the TLA+ community modules
// (github.com/tlaplus/CommunityModules, MIT license, see community/LICENSE).
package stdlib

import (
	"embed"
	"io/fs"
)

//go:embed community/*.tla
var community embed.FS

// Module returns the source of an embedded module.
func Module(name string) (string, bool) {
	b, err := fs.ReadFile(community, "community/"+name+".tla")
	if err != nil {
		return "", false
	}
	return string(b), true
}
