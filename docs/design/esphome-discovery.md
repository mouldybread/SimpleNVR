# ESPHome integration: discovery (CP7)

Tracking issue: #35. Library: `github.com/brutella/dnssd` (MIT), used only in `internal/esphome/advertise.go`.

## What is announced

While the server listens, it announces one service:

| Part | Value |
|---|---|
| Service | `_esphomelib._tcp` in `local` |
| Instance and host name | the device name, for example `simplenvr-0a1b` (`simplenvr-0a1b.local`) |
| Port | the port the server listens on (6053) |
| `friendly_name` | `SimpleNVR` |
| `version` | the ESPHome release followed (`2026.11.3`) |
| `mac` | the identity MAC as 12 lowercase hex digits with no separators, as ESPHome writes it |
| `api_encryption` | `Noise_NNpsk0_25519_ChaChaPoly_SHA256`, when there is a key (always, in the SimpleNVR build) |

ESPHome also publishes `platform`, `board`, `network` and `config_hash`. They describe an ESP device and mean nothing here, so they are left out. The record names and the `mac` format were read in `mdns_component.cpp` of ESPHome 2026.11.

## Behaviour

- The announcement starts after the port is open and ends with the server, so the device is not announced while it cannot be reached. Turning the feature off stops it (the responder says goodbye).
- If the announcement cannot start or ends (no multicast, no interface), the server logs one line that says to add the device by host and port, and tries again every 30 seconds. The API keeps running.
- `SIMPLENVR_ESPHOME_DISABLE_MDNS=1` turns the announcement off.
- If another device already has the name, the responder picks another instance name. The device is then added under that name.

## Docker

The default Docker bridge network does not carry multicast, so on it nothing reaches Home Assistant by mDNS. Add the device by host and port 6053 and publish the port. Host networking would carry mDNS but also exposes the HTTPS port; that waits for a listen-address setting (open question in #35).

## Not verified

- The dnssd calls (`NewService`, `NewResponder`, `Add`, `Respond`) were written from the package documentation and not compiled.
- No test announces on a real network. Unit tests check the records and the wiring with a fake announcer. Discovery by Home Assistant is checked by hand in CP9, on a host-networked or macvlan container.
