# Bidirectional LAN Discovery and JWT Recognition

CrossBoard uses private IPv4 UDP discovery on port `45454` followed by a bounded parallel HTTP `/discover` sweep when UDP does not identify a paired Android device. The PC probes contain no JWT. A phone's JWT is accepted only from a unicast private-LAN response and must pass signature and current-version validation before it can update the saved device address.

Discovery only runs against RFC-1918 IPv4 interfaces and their local subnet (at most eight subnets, with at most a `/24` scanned per interface). Loopback, IPv6, public addresses, HTTP redirects, and non-CrossBoard responses are excluded.

## Android discovers the PC

Android broadcasts this probe without credentials:

```json
{
  "type": "crossboard_discover",
  "magic": "CROSSBOARD_DISCOVER_V1",
  "role": "client",
  "platform": "android"
}
```

The PC replies by unicast to the request's source address and port:

```json
{
  "app": "CrossBoard",
  "role": "server",
  "name": "My-PC",
  "platform": "linux",
  "port": 5050
}
```

Android may then make a direct unicast HTTP request to the returned PC address. The PC supports `GET` and `POST /discover`; clients send both app marker headers. The stored Bearer JWT is optional for initial discovery.

### Paired Android request

```http
GET /discover HTTP/1.1
Host: 192.168.1.50:5050
Authorization: Bearer <stored_jwt>
is_app: true
X-Is-App: true
X-Device-Port: 80
X-Device-Name: Google Pixel 9
```

The PC validates the signature and checks that the token's `pair_id` and `ver` match its current pairing state. If valid, it records the request's observed private IPv4 address and `X-Device-Port`, then returns `200 OK` with `paired: true` and `authorized: true`. It never echoes the JWT.

### Missing, invalid, or revoked token

Without a token, the PC returns `200 OK` with `paired: false` and `access_denied: true`, allowing the app to show its Pair prompt. An invalid or revoked token returns `403 Forbidden` with the same discovery identity and pairing-required fields. Neither response changes the saved device address.

## PC discovers Android and refreshes its address

At startup and periodically, the PC sends a credential-free UDP probe to each private subnet's directed broadcast address:

```json
{
  "type": "crossboard_discover",
  "magic": "CROSSBOARD_DISCOVER_V1",
  "role": "server"
}
```

If UDP yields no verified paired device, the PC makes a bounded parallel `GET /discover` sweep over private subnet hosts using the configured or previously stored device port. Probes include app marker headers but never an Authorization header.

The paired Android app may reply to the UDP probe by unicast to the PC's source address and port, or respond to the unicast HTTP request:

```json
{
  "status": "ok",
  "app": "CrossBoard",
  "role": "client",
  "platform": "android",
  "device_name": "Google Pixel 9",
  "is_app": true,
  "listening_port": 80,
  "paired": true,
  "token": "<stored_jwt>",
  "token_type": "Bearer"
}
```

The PC accepts such a response only when it comes from a private IPv4 source, identifies as a paired CrossBoard client, and includes a Bearer token that validates against the PC's current pair ID and version. The verified source IP and `listening_port` are persisted as the paired device address. Tokens are held only in memory while verifying and are never logged or returned in discovery responses. Unpaired, malformed, mismatched, stale, or invalid-token responses do not update pairing state.

## Pairing gate and stored port

Discovery never creates a pairing or advances the token version. If the phone has no valid JWT, the PC marks itself `paired: false` / `access_denied: true` so the client can save the server address and prompt the user to pair. A verified discovery updates the saved phone IP and port; clipboard requests use that saved port, while ADB and scrcpy continue to use the current phone IP.
