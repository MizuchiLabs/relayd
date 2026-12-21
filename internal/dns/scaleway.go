package dns

import "github.com/libdns/scaleway"

// newScaleway hides SetRecords, since libdns/scaleway looks for the old record by its new TTL and never finds it.
func newScaleway(env env) client {
	return struct{ client }{&scaleway.Provider{SecretKey: env("TOKEN"), OrganizationID: env("ORGANIZATION_ID")}}
}
