# UniFi

```env
RELAYD_PROVIDER_UNIFI_TYPE=unifi
RELAYD_PROVIDER_UNIFI_SCOPE=local
RELAYD_PROVIDER_UNIFI_URL=https://192.168.1.1
RELAYD_PROVIDER_UNIFI_TOKEN=api-token
RELAYD_PROVIDER_UNIFI_ZONES=example.com
RELAYD_PROVIDER_UNIFI_SITE=default # Optional, site name or ID
RELAYD_PROVIDER_UNIFI_INSECURE=true # Optional, default true for the self-signed certificate
```

- **Scope**: `local`
- **Requires**: A UniFi API key. Username and password don't work.
- **TLS**: UniFi gateways ship with a self-signed certificate, so certificate checks are off by default. If the gateway has a trusted certificate, set `INSECURE=false` to verify it.

### Adopting Existing Domains

If a host already has a record that `relayd` didn't create, `relayd` logs a warning and skips that host. This is the same for every provider, unless force mode is on.

To hand the host over to `relayd`, delete the record in the UniFi UI. `relayd` creates its own on the next sync, which runs every `RELAYD_INTERVAL` (default `5m`) and whenever a container changes.
