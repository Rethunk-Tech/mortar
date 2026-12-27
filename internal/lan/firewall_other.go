//go:build !windows

package lan

func firewallBlocked() (bool, error) { return false, nil }

func fixFirewall() error { return nil }

// AllowFirewall is the Windows self-elevated firewall step; elsewhere there is nothing to allow.
func AllowFirewall() error { return nil }
