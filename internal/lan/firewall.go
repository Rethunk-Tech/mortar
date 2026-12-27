package lan

import "github.com/Rethunk-Tech/go-desktopenv/firewall"

// FirewallBlocked reports whether the operating system firewall is not yet set up so that Mortar can listen without a
// system prompt. When the state cannot be read it reports true, so the caller offers the fix.
func (s *Service) FirewallBlocked() bool {
	blocked, err := s.checkFirewall()
	return blocked || err != nil
}

// FixFirewall writes Mortar's Windows Firewall rule; it does nothing elsewhere.
func (s *Service) FixFirewall() error {
	return fixFirewall()
}

// rulesBlock reports whether rules keep exe from being reached on the connected networks (their profile bits). Earlier
// releases blocked Public networks; those rules still do while no connected network is Public.
func rulesBlock(rules []firewall.Rule, exe string, connected int32) bool {
	if !firewall.Blocked(rules, exe, true) {
		return false
	}
	return connected&firewall.ProfilePublic != 0 || firewall.Blocked(rules, exe, false)
}

// AllowFirewallFlag is the internal argument of the elevated Mortar that writes the firewall rule.
const AllowFirewallFlag = "--firewall-allow"
