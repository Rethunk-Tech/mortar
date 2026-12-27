package lan

import (
	"strings"
	"testing"

	"github.com/Rethunk-Tech/go-desktopenv/firewall"
	"github.com/Rethunk-Tech/mortar/internal/settings"
)

func TestRulesBlock(t *testing.T) {
	t.Parallel()
	const exe = `C:\Mortar\mortar.exe`
	rule := func(allow bool, profiles int32) firewall.Rule {
		return firewall.Rule{App: exe, Inbound: true, Allow: allow, Enabled: true, Profiles: profiles}
	}
	current := []firewall.Rule{rule(true, firewall.ProfilesAll)}
	earlier := []firewall.Rule{rule(true, firewall.ProfilesLocal), rule(false, firewall.ProfilePublic)}
	for name, tc := range map[string]struct {
		rules     []firewall.Rule
		connected int32
		want      bool
	}{
		"no rules":                          {nil, firewall.ProfilePrivate, true},
		"current rule, public":              {current, firewall.ProfilePublic, false},
		"earlier rules, private":            {earlier, firewall.ProfilePrivate, false},
		"earlier rules, public":             {earlier, firewall.ProfilePublic, true},
		"earlier rules, public and private": {earlier, firewall.ProfilePublic | firewall.ProfilePrivate, true},
	} {
		if got := rulesBlock(tc.rules, exe, tc.connected); got != tc.want {
			t.Errorf("%s: rulesBlock = %v, want %v", name, got, tc.want)
		}
	}
}

func TestApplyDoesNotListenAtLaunchWithoutRules(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		blocked    bool
		wantListen bool
	}{"rules missing": {true, false}, "rules present": {false, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store, err := settings.OpenIn(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Update(func(v *settings.Settings) { v.LanSharing, v.LanStarted = true, true }); err != nil {
				t.Fatal(err)
			}
			svc := NewService(Deps{Settings: store})
			svc.checkFirewall = func() (bool, error) { return tc.blocked, nil }
			t.Cleanup(svc.Shutdown)
			if err := svc.Apply(); err != nil {
				if tc.wantListen && strings.Contains(err.Error(), "no multicast listeners") {
					t.Skip(err)
				}
				t.Fatal(err)
			}
			if got := svc.listening(); got != tc.wantListen {
				t.Errorf("listening = %v, want %v", got, tc.wantListen)
			}
			if got := store.Get().LanStarted; got != tc.wantListen {
				t.Errorf("lanStarted = %v, want %v", got, tc.wantListen)
			}
		})
	}
}
