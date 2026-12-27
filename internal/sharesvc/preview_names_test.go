package sharesvc

import (
	"context"
	"testing"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/share"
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

func TestSharedMetadataDrawsTheRowWithoutAskingTheSite(t *testing.T) {
	m := Mod{Site: SiteNexus, Name: "Nexus mod 1"}
	ref := share.Ref{ModID: 1, FileID: 2, Title: "Lookup", Label: "1.2", Picture: "p"}
	described(ref, &m)
	r := &resolver{pages: func(context.Context, []int) (map[int]nexusmods.Page, error) {
		t.Error("asked Nexus for a page")
		return map[int]nexusmods.Page{}, nil
	}}
	r.picture(t.Context(), []Mod{m})
	if m.Name != "Lookup" || m.Version != "1.2" || m.Icon != "p" {
		t.Errorf("row = %+v", m)
	}
}
