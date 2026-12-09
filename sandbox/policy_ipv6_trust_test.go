package sandbox

import (
	"context"
	"strings"
	"testing"
)

// trustPolicy builds a policy covering both "trusted.example" and
// "untrusted.example" (so both are in task scope), but TrustedIPv6Domains
// only lists "trusted.example" -- the global egress allowlist's entry, as
// opposed to an ordinary task-scope domain.
func trustPolicy(t *testing.T, answers map[string][]string) *EgressPolicy {
	t.Helper()
	p, err := NewEgressPolicy("ipv6-trust", []string{"trusted.example", "untrusted.example"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.TrustedIPv6Domains = []string{"trusted.example"}
	p.Resolver = tableResolver(answers)
	return p
}

// A trusted domain's public IPv6 answer is allowed, by both CheckURL and the
// dial-time ResolveAndCheck.
func TestTrustedDomainAllowsPublicIPv6(t *testing.T) {
	p := trustPolicy(t, map[string][]string{
		"trusted.example":      {"2606:4700:7::60"},
		"sub.trusted.example":  {"2a06:98c1:58::60"},
		"both.trusted.example": {"93.184.216.34", "2606:4700:7::60"},
	})
	for _, u := range []string{
		"http://trusted.example/",
		"http://sub.trusted.example/", // subdomain: same suffix match as Domains
		"http://both.trusted.example/",
	} {
		if err := p.CheckURL(context.Background(), u); err != nil {
			t.Errorf("CheckURL(%s) = %v, want allowed", u, err)
		}
	}
	if ip, err := p.ResolveAndCheck(context.Background(), "trusted.example"); err != nil || ip.String() != "2606:4700:7::60" {
		t.Errorf("ResolveAndCheck(trusted.example) = %v, %v; want the public IPv6 answer", ip, err)
	}
}

// The same public IPv6 answer is still denied for a domain not in
// TrustedIPv6Domains, even though it is in ordinary task scope.
func TestUntrustedDomainStillDeniesIPv6(t *testing.T) {
	p := trustPolicy(t, map[string][]string{
		"untrusted.example": {"2606:4700:7::60"},
	})
	err := p.CheckURL(context.Background(), "http://untrusted.example/")
	if err == nil || !strings.Contains(err.Error(), "egress denied") {
		t.Fatalf("CheckURL(untrusted.example) = %v, want a denial", err)
	}
	if _, err := p.ResolveAndCheck(context.Background(), "untrusted.example"); err == nil {
		t.Fatal("ResolveAndCheck(untrusted.example) = nil, want a denial")
	}
}

// A trusted domain's IPv6 answer still gets no free pass for the genuinely
// dangerous ranges: loopback, link-local, unique-local and cloud metadata are
// denied exactly as for an untrusted domain.
func TestTrustedDomainStillDeniesDangerousIPv6(t *testing.T) {
	p := trustPolicy(t, map[string][]string{
		"loopback.trusted.example":  {"::1"},
		"linklocal.trusted.example": {"fe80::1"},
		"ula.trusted.example":       {"fc00::1"},
		"awsmeta.trusted.example":   {"fd00:ec2::254"},
		"dualbad.trusted.example":   {"93.184.216.34", "fe80::1"}, // one bad answer denies the whole name
	})
	for _, host := range []string{"loopback", "linklocal", "ula", "awsmeta", "dualbad"} {
		u := "http://" + host + ".trusted.example/"
		err := p.CheckURL(context.Background(), u)
		if err == nil || !strings.Contains(err.Error(), "egress denied") {
			t.Errorf("CheckURL(%s) = %v, want a denial", u, err)
		}
	}
}
