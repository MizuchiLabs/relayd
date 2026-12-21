package dns

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/libdns/cloudflare"
	"github.com/libdns/digitalocean"
	"github.com/libdns/libdns"
	"github.com/libdns/linode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mizuchilabs/relayd/internal/dns/unifi"
)

func load(t *testing.T, vars map[string]string) *Provider {
	t.Helper()
	vars["ZONES"] = "example.com"
	p, err := newProvider("X", func(key string) string { return vars[key] })
	require.NoError(t, err)
	return p
}

func TestLoadProviders(t *testing.T) {
	t.Setenv("RELAYD_PROVIDER_CF_TYPE", "cloudflare")
	t.Setenv("RELAYD_PROVIDER_CF_ZONES", " Example.com , example.org,")
	t.Setenv("RELAYD_PROVIDER_PI_HOLE_TYPE", "pihole")
	t.Setenv("RELAYD_PROVIDER_PI_HOLE_SCOPE", "local")
	t.Setenv("RELAYD_PROVIDER_PI_HOLE_ZONES", "home.lan")

	providers, err := LoadProviders()
	require.NoError(t, err)
	require.Len(t, providers, 2)

	cf := providers[0]
	assert.Equal(t, "CF", cf.Name)
	assert.Equal(t, "public", cf.Scope)
	assert.Equal(t, []string{"example.com", "example.org"}, cf.Zones)
	assert.False(t, cf.Force)

	pi := providers[1]
	assert.Equal(t, "PI_HOLE", pi.Name)
	assert.Equal(t, "local", pi.Scope)
	assert.True(t, pi.Force, "pihole always runs in force mode")
}

func TestNewProviderErrors(t *testing.T) {
	t.Parallel()
	tests := map[string]map[string]string{
		"unknown type":  {"TYPE": "nope", "ZONES": "example.com"},
		"missing zones": {"TYPE": "hetzner"},
		"bad scope":     {"TYPE": "hetzner", "ZONES": "example.com", "SCOPE": "private"},
		"bad force":     {"TYPE": "hetzner", "ZONES": "example.com", "FORCE": "yes please"},
		"bad proxied":   {"TYPE": "cloudflare", "ZONES": "example.com", "PROXIED": "maybe"},
		"bad insecure":  {"TYPE": "unifi", "ZONES": "example.com", "INSECURE": "maybe"},
	}
	for name, vars := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := newProvider("X", func(key string) string { return vars[key] })
			assert.Error(t, err)
		})
	}
}

func TestCloudflareProxiedDefault(t *testing.T) {
	t.Parallel()
	proxied := func(scope, value string) bool {
		p := load(t, map[string]string{"TYPE": "cloudflare", "SCOPE": scope, "PROXIED": value})
		on := p.client.(*cloudflare.Provider).HTTPClient != nil
		assert.Equal(t, on, p.IgnoreTTL, "proxied records are always auto TTL")
		return on
	}

	assert.True(t, proxied("public", ""), "public defaults to proxied")
	assert.False(t, proxied("local", ""), "local must not proxy private IPs by default")
	assert.False(t, proxied("public", "false"))
	assert.True(t, proxied("local", "true"))
}

func TestUnifiInsecureDefault(t *testing.T) {
	t.Parallel()
	insecure := func(value string) bool {
		c, err := newUnifi(func(key string) string {
			if key == "INSECURE" {
				return value
			}
			return ""
		})
		require.NoError(t, err)
		return c.(*unifi.Provider).Insecure
	}

	assert.True(t, insecure(""), "unifi accepts its self-signed cert by default")
	assert.False(t, insecure("false"))
}

func TestProxiedClient(t *testing.T) {
	t.Parallel()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = nil
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
	}))
	defer srv.Close()
	c := &proxiedClient{client: srv.Client()}

	send := func(method, body string) {
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL, strings.NewReader(body))
		require.NoError(t, err)
		resp, err := c.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
	}

	send(http.MethodPost, `{"type":"A","name":"app","content":"1.2.3.4"}`)
	assert.Equal(t, true, got["proxied"])
	assert.Equal(t, "1.2.3.4", got["content"])

	send(http.MethodPost, `{"type":"TXT","name":"relayd.app","content":"x"}`)
	assert.NotContains(t, got, "proxied", "TXT records can't be proxied")
}

func TestFromLibDNSNormalizes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   libdns.RR
		want Record
	}{
		{
			libdns.RR{Type: "txt", Name: "Relayd.App", Data: `"managed-by=relayd-x"`},
			Record{Type: "TXT", Name: "relayd.app", Value: "managed-by=relayd-x"},
		},
		{
			libdns.RR{Type: "AAAA", Name: "", Data: "2001:0db8:0:0::1", TTL: time.Minute},
			Record{Type: "AAAA", Name: "@", Value: "2001:db8::1", TTL: time.Minute},
		},
		{libdns.RR{Type: "A", Name: "app", Data: "1.2.3.4"}, Record{Type: "A", Name: "app", Value: "1.2.3.4"}},
	}
	for _, tt := range tests {
		got := fromLibDNS(tt.in)
		got.raw = nil
		assert.Equal(t, tt.want, got)
	}
}

func TestParseTTL(t *testing.T) {
	t.Parallel()
	tests := map[string]time.Duration{
		"":       0,
		"0":      0,
		"300":    5 * time.Minute,
		"5m":     5 * time.Minute,
		"1h30m":  90 * time.Minute,
		"10":     time.Minute,
		"999999": 24 * time.Hour,
		"90.4s":  90 * time.Second,
	}
	for in, want := range tests {
		got, err := ParseTTL(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	_, err := ParseTTL("soon")
	assert.Error(t, err)
}

func TestProviderTTLDefaults(t *testing.T) {
	t.Parallel()
	assert.Zero(t, load(t, map[string]string{"TYPE": "cloudflare"}).TTL, "cloudflare has auto TTL")
	assert.Zero(t, load(t, map[string]string{"TYPE": "unifi"}).TTL, "unifi has auto TTL")
	assert.Equal(t, 5*time.Minute, load(t, map[string]string{"TYPE": "route53"}).TTL, "route53 treats 0 as 0")
	assert.Equal(t, time.Hour, load(t, map[string]string{"TYPE": "powerdns", "TTL": "1h"}).TTL)

	pi := load(t, map[string]string{"TYPE": "pihole", "TTL": "1h"})
	assert.Zero(t, pi.TTL)
	assert.True(t, pi.IgnoreTTL)
}

// fakeClient records calls and can not update records. fakeSetter can.
type fakeClient struct {
	calls   []string
	deleted []libdns.Record
}

func (f *fakeClient) GetRecords(context.Context, string) ([]libdns.Record, error) {
	return nil, nil
}

func (f *fakeClient) AppendRecords(_ context.Context, _ string, r []libdns.Record) ([]libdns.Record, error) {
	f.calls = append(f.calls, "append "+r[0].RR().Name)
	return r, nil
}

func (f *fakeClient) DeleteRecords(_ context.Context, _ string, r []libdns.Record) ([]libdns.Record, error) {
	f.calls = append(f.calls, "delete "+r[0].RR().Name)
	f.deleted = append(f.deleted, r...)
	return r, nil
}

type fakeSetter struct {
	fakeClient

	set []libdns.Record
}

func (f *fakeSetter) SetRecords(_ context.Context, _ string, r []libdns.Record) ([]libdns.Record, error) {
	f.calls = append(f.calls, "set "+r[0].RR().Name)
	f.set = append(f.set, r...)
	return r, nil
}

func TestApplyOrder(t *testing.T) {
	t.Parallel()
	c := &fakeSetter{}
	p := &Provider{client: c}
	err := p.Apply(t.Context(), "example.com.", ChangeSet{
		Create: []Record{{Type: "A", Name: "new", Value: "1.2.3.4"}},
		Update: []Record{{Type: "A", Name: "ttl", Value: "1.2.3.4", TTL: time.Minute}},
		Delete: []Record{{Type: "A", Name: "old", Value: "1.2.3.4"}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"append new", "set ttl", "delete old"}, c.calls)
	assert.Equal(t, time.Minute, c.set[0].RR().TTL, "update must carry the new TTL")
}

func TestRoute53FindsZoneByName(t *testing.T) {
	var lastPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		w.Header().Set("Content-Type", "text/xml")
		if strings.HasSuffix(r.URL.Path, "/hostedzonesbyname") {
			_, _ = io.WriteString(w, `<ListHostedZonesByNameResponse><HostedZones><HostedZone>
				<Id>/hostedzone/Z1</Id><Name>example.com.</Name></HostedZone></HostedZones></ListHostedZonesByNameResponse>`)
			return
		}
		_, _ = io.WriteString(w, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet>
			<Name>app.example.com.</Name><Type>A</Type><TTL>300</TTL><ResourceRecords><ResourceRecord>
			<Value>1.2.3.4</Value></ResourceRecord></ResourceRecords></ResourceRecordSet></ResourceRecordSets>
			<IsTruncated>false</IsTruncated></ListResourceRecordSetsResponse>`)
	}))
	defer srv.Close()
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	t.Setenv("AWS_ACCESS_KEY_ID", "x")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "x")
	t.Setenv("AWS_REGION", "us-east-1")

	p := load(t, map[string]string{"TYPE": "route53"})
	records, err := p.Records(t.Context(), p.Zones[0])
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "app", records[0].Name)
	assert.Equal(t, "/2013-04-01/hostedzone/Z1/rrset", lastPath)
}

func TestLimitTTL(t *testing.T) {
	t.Parallel()
	limit := func(typ string, ttl time.Duration) time.Duration {
		return load(t, map[string]string{"TYPE": typ}).LimitTTL(ttl)
	}

	assert.Equal(t, time.Hour, limit("namecheap", time.Hour))
	assert.Equal(t, 60000*time.Second, limit("namecheap", 24*time.Hour))

	assert.Equal(t, 5*time.Minute, limit("linode", time.Minute))
	assert.Equal(t, 5*time.Minute, limit("linode", 10*time.Minute))
	assert.Equal(t, time.Hour, limit("linode", 50*time.Minute))
	assert.Equal(t, 24*time.Hour, limit("linode", 24*time.Hour))
}

func TestLinodeKeepsLogger(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	before := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(before) })

	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := newLinode(func(string) string { return "" }).(linodeClient)
	c.APIURL = srv.URL

	_, err := c.GetRecords(t.Context(), "example.com")
	require.Error(t, err)
	assert.Same(t, logger, slog.Default())
}

func TestLinodeUpdatesDualStack(t *testing.T) {
	before := slog.Default()
	t.Cleanup(func() { slog.SetDefault(before) })

	var created, deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete:
			deleted = append(deleted, path.Base(r.URL.Path))
			_, _ = io.WriteString(w, `{}`)
		case r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			created = append(created, string(body))
			_, _ = w.Write(body)
		case strings.HasSuffix(r.URL.Path, "/records"):
			_, _ = io.WriteString(w, `{"pages":1,"data":[
				{"id":1,"type":"A","name":"app","target":"1.2.3.4","ttl_sec":3600},
				{"id":2,"type":"AAAA","name":"app","target":"2001:db8::1","ttl_sec":3600}]}`)
		default:
			_, _ = io.WriteString(w, `{"pages":1,"data":[{"id":9,"domain":"example.com"}]}`)
		}
	}))
	defer srv.Close()

	p := &Provider{client: linodeClient{&linode.Provider{APIURL: srv.URL}, before}}
	err := p.Apply(t.Context(), "example.com", ChangeSet{Update: []Record{
		{Type: "A", Name: "app", Value: "1.2.3.4", TTL: 5 * time.Minute},
		{Type: "AAAA", Name: "app", Value: "2001:db8::1", TTL: 5 * time.Minute},
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"1", "2"}, deleted, "the old A and AAAA records must be gone")
	require.Len(t, created, 2)
	assert.Contains(t, created[0], `"ttl_sec":300`)
	assert.Contains(t, created[1], `"ttl_sec":300`)
}

func TestApplyUpdateSendsNewTTL(t *testing.T) {
	t.Parallel()
	old := libdns.RR{Type: "A", Name: "app", Data: "1.2.3.4", TTL: time.Hour}
	updated := old
	updated.TTL = time.Minute
	record := Record{Type: "A", Name: "app", Value: "1.2.3.4", TTL: time.Minute}

	c := &fakeSetter{}
	p := &Provider{client: c}
	record.raw = old
	require.NoError(t, p.Apply(t.Context(), "example.com", ChangeSet{Update: []Record{record}}))
	assert.Equal(t, updated, c.set[0].RR())

	record.raw = digitalocean.DNS{ID: "2", Record: old}
	require.NoError(t, p.Apply(t.Context(), "example.com", ChangeSet{Update: []Record{record}}))
	assert.Equal(t, digitalocean.DNS{ID: "2", Record: updated}, c.set[1], "digitalocean needs the ID")
}

func TestApplyReplacesWithoutSetter(t *testing.T) {
	t.Parallel()
	assert.NotImplements(t, (*libdns.RecordSetter)(nil), newScaleway(func(string) string { return "" }),
		"libdns/scaleway can't update a TTL")

	a := libdns.RR{Type: "A", Name: "a", Data: "1.2.3.4", TTL: time.Hour}
	b := libdns.RR{Type: "A", Name: "b", Data: "1.2.3.4", TTL: time.Hour}
	c := &fakeClient{}
	p := &Provider{client: c}
	err := p.Apply(t.Context(), "example.com", ChangeSet{Update: []Record{
		{Type: "A", Name: "a", Value: "1.2.3.4", TTL: time.Minute, raw: a},
		{Type: "A", Name: "b", Value: "1.2.3.4", TTL: time.Minute, raw: b},
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"delete a", "append a", "delete b", "append b"}, c.calls,
		"one at a time, so a failure takes down one host at most")
	assert.Equal(t, []libdns.Record{a, b}, c.deleted, "must delete by the old TTL")
}
