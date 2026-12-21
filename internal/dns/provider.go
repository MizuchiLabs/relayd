// Package dns loads the configured DNS providers and talks to them through libdns.
package dns

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/libdns/libdns"
)

type client interface {
	libdns.RecordGetter
	libdns.RecordAppender
	libdns.RecordDeleter
}

// defaultTTL is for providers where a zero TTL really means zero instead of auto.
const defaultTTL = 5 * time.Minute

// env reads RELAYD_PROVIDER_<NAME>_<key> for one provider.
type env func(key string) string

type Provider struct {
	Name  string
	Scope string
	Zones []string
	Force bool
	// TTL is the default for this provider's records. Zero leaves it to the provider (auto or zone default).
	TTL time.Duration
	// IgnoreTTL is set when the provider gives no control over the TTL.
	IgnoreTTL bool
	// LimitTTL turns an explicit TTL into one the provider accepts. Nil means it accepts any.
	LimitTTL func(time.Duration) time.Duration
	client   client
}

// LoadProviders builds a provider for every RELAYD_PROVIDER_<NAME>_TYPE variable.
func LoadProviders() ([]*Provider, error) {
	var providers []*Provider
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		name, ok := strings.CutPrefix(key, "RELAYD_PROVIDER_")
		if !ok {
			continue
		}
		if name, ok = strings.CutSuffix(name, "_TYPE"); !ok || name == "" {
			continue
		}
		p, err := newProvider(name, func(key string) string {
			return strings.TrimSpace(os.Getenv("RELAYD_PROVIDER_" + name + "_" + key))
		})
		if err != nil {
			return nil, fmt.Errorf("provider %s: %w", name, err)
		}
		providers = append(providers, p)
	}
	slices.SortFunc(providers, func(a, b *Provider) int { return cmp.Compare(a.Name, b.Name) })
	return providers, nil
}

func newProvider(name string, env env) (*Provider, error) {
	p := &Provider{
		Name:  name,
		Scope: strings.ToLower(cmp.Or(env("SCOPE"), "public")),
	}
	if p.Scope != "public" && p.Scope != "local" {
		return nil, fmt.Errorf("scope must be public or local, got %q", p.Scope)
	}

	for zone := range strings.SplitSeq(env("ZONES"), ",") {
		if zone = strings.ToLower(strings.TrimSpace(zone)); zone != "" {
			p.Zones = append(p.Zones, zone)
		}
	}
	if len(p.Zones) == 0 {
		return nil, errors.New("ZONES is required")
	}

	var err error
	if p.Force, err = parseBool(env("FORCE"), false); err != nil {
		return nil, fmt.Errorf("FORCE: %w", err)
	}
	if p.TTL, err = ParseTTL(env("TTL")); err != nil {
		return nil, fmt.Errorf("TTL: %w", err)
	}

	switch typ := env("TYPE"); typ {
	case "cloudflare":
		// Proxying a private IP breaks the record, so only public providers proxy by default.
		// Cloudflare fixes the TTL of proxied records to auto.
		p.IgnoreTTL, err = parseBool(env("PROXIED"), p.Scope == "public")
		p.client = newCloudflare(env, p.IgnoreTTL)
	case "digitalocean":
		p.client = newDigitalOcean(env)
	case "hetzner":
		p.client = newHetzner(env)
	case "linode":
		p.LimitTTL = nearestLinodeTTL
		p.client = newLinode(env)
	case "namecheap":
		// https://www.namecheap.com/support/api/methods/domains-dns/set-hosts/
		p.LimitTTL = func(ttl time.Duration) time.Duration { return min(ttl, 60000*time.Second) }
		p.client = newNamecheap(env)
	case "pihole":
		// Pi-hole has no TXT records, so ownership tracking can't work.
		p.Force = true
		p.TTL, p.IgnoreTTL = 0, true
		p.client, err = newPihole(env)
	case "powerdns":
		p.TTL = cmp.Or(p.TTL, defaultTTL)
		p.client = newPowerDNS(env)
	case "rfc2136":
		p.TTL = cmp.Or(p.TTL, defaultTTL)
		p.client = newRFC2136(env)
	case "route53":
		p.TTL = cmp.Or(p.TTL, defaultTTL)
		// libdns/route53 only finds a zone by name when it ends in a dot.
		for i, zone := range p.Zones {
			p.Zones[i] = withDot(zone)
		}
		p.client = newRoute53(env)
	case "scaleway":
		p.client = newScaleway(env)
	case "unifi":
		p.client, err = newUnifi(env)
	default:
		return nil, fmt.Errorf("unsupported type %q", typ)
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ParseTTL reads a TTL as seconds ("300") or a duration ("5m"). Empty means zero (auto).
// Values are clamped to 60s..24h. Stricter providers set LimitTTL.
func ParseTTL(value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	ttl, err := time.ParseDuration(value)
	if secs, serr := strconv.Atoi(value); serr == nil {
		// Bound secs before scaling so huge values can't overflow and wrap sign.
		ttl, err = time.Duration(min(max(secs, -1), 24*60*60))*time.Second, nil
	}
	if err != nil {
		return 0, fmt.Errorf("invalid TTL %q", value)
	}
	if ttl == 0 {
		return 0, nil
	}
	return min(max(ttl, time.Minute), 24*time.Hour).Round(time.Second), nil
}

func parseBool(value string, fallback bool) (bool, error) {
	if value == "" {
		return fallback, nil
	}
	return strconv.ParseBool(value)
}
