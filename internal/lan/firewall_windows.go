//go:build windows

package lan

import (
	"fmt"
	"os"

	"github.com/Rethunk-Tech/go-desktopenv/firewall"
)

const (
	ruleName = "Mortar"
	// publicRuleName is the Public-network block earlier releases wrote; AllowFirewall removes it.
	publicRuleName = "Mortar (public networks)"
)

func firewallBlocked() (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return true, fmt.Errorf("find Mortar executable: %w", err)
	}
	rules, err := firewall.Rules()
	if err != nil {
		return true, err
	}
	connected, err := firewall.CurrentProfileTypes()
	if err != nil {
		return true, err
	}
	return rulesBlock(rules, exe, connected), nil
}

// AllowFirewall is the elevated step. It writes Mortar's inbound allow rule for every network type, Public
// included, so Windows never prompts; lanListener still refuses peers outside the local network.
func AllowFirewall() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return firewall.Add(exe, ruleName, publicRuleName, true)
}

func fixFirewall() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find Mortar executable: %w", err)
	}
	return firewall.Elevate(exe, AllowFirewallFlag)
}
