package dns

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/libdns/libdns"
	"github.com/libdns/linode"
)

// Linode rounds any other TTL: https://techdocs.akamai.com/linode-api/reference/post-domain-record
var linodeTTLs = []time.Duration{
	5 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, 24 * time.Hour,
}

type linodeClient struct {
	*linode.Provider

	logger *slog.Logger
}

func newLinode(env env) client {
	return linodeClient{&linode.Provider{APIToken: env("TOKEN")}, slog.Default()}
}

// GetRecords is always called first, and libdns/linode replaces the global logger on its first call.
func (l linodeClient) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	defer slog.SetDefault(l.logger)
	return l.Provider.GetRecords(ctx, zone)
}

// SetRecords goes one by one, since libdns/linode forgets the A record when a host's AAAA is in the same call.
func (l linodeClient) SetRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	for i, r := range records {
		if _, err := l.Provider.SetRecords(ctx, zone, []libdns.Record{r}); err != nil {
			return records[:i], err
		}
	}
	return records, nil
}

func nearestLinodeTTL(ttl time.Duration) time.Duration {
	return slices.MinFunc(linodeTTLs, func(a, b time.Duration) int {
		return cmp.Compare((a - ttl).Abs(), (b - ttl).Abs())
	})
}
