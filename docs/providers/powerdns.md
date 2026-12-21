# PowerDNS

```env
RELAYD_PROVIDER_PDNS_TYPE=powerdns
RELAYD_PROVIDER_PDNS_SCOPE=local
RELAYD_PROVIDER_PDNS_URL=http://your-pdns-api:8081
RELAYD_PROVIDER_PDNS_TOKEN=your-api-key
RELAYD_PROVIDER_PDNS_ZONES=example.com
```

- **Scope**: `local` for internal zones. Leave it out to publish the public IP.
- **Requires**: PowerDNS API key and URL.
