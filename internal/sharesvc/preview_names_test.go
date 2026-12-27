package sharesvc

import (
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/profile"
)

func TestInstalledNexusModKeepsItsNameWithoutNexus(t *testing.T) {
	r := &resolver{infos: map[int]*modInfo{5: {failed: true}, 6: {failed: true}}, storedKeys: map[string]bool{}}
	here := profile.Installed{Key: nexusMod("", 5, 50, StateDownload).Key}
	here.Name, here.Author = "Automate", "Pathoschild"
	r.installed = []profile.Installed{here}
	if got := r.nexus(5, 50, StateDownload); got.Name != "Automate" || got.Author != "Pathoschild" {
		t.Fatalf("an installed mod is named by its own manifest: %+v", got)
	}
	if got := r.nexus(6, 60, StateDownload); got.Name != "Nexus mod 6" {
		t.Fatalf("a mod nobody can name falls back to its page number: %+v", got)
	}
}
