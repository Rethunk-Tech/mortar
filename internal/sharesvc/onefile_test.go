package sharesvc

import (
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/mod"
)

func TestADownloadHoldingTwoModsIsPlannedOnce(t *testing.T) {
	t.Parallel()
	mods := []Mod{
		{Key: "a", Site: SiteNexus, ModID: 22848, FileID: 121594, State: StateDownload},
		{Key: "b", Site: SiteNexus, ModID: 22848, FileID: 121594, State: StateDownload, Disabled: []mod.ID{"cp.mead"}},
		{Key: "c", Site: SiteNexus, ModID: 1, FileID: 2, State: StateDownload},
	}
	plan := planImport("stardew", &session{}, mods, nil, nil, nil, false, false)
	if len(plan.reqs) != 2 || len(plan.reqs[0].Disabled) != 1 {
		t.Fatalf("requests = %+v", plan.reqs)
	}
}
