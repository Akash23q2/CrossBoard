# Pairing and authentication

The desktop server accepts one active pair. Starting a new pair advances the stored version, which revokes tokens issued for an earlier version.

```mermaid
sequenceDiagram
    participant Operator
    participant Server as Desktop server
    participant App as Android companion

    Operator->>Server: Press p
    Server-->>Operator: Temporary pairing code
    Operator->>App: Enter code and server address
    App->>Server: POST /pair
    Server->>Server: Validate code; increment version
    Server-->>App: Signed JWT with pair_id and ver
    App->>Server: Authorization: Bearer token
    Server->>Server: Verify HS256 signature and current ver
```

## Pair request

```http
POST /pair HTTP/1.1
Content-Type: application/json
is_app: true
X-Is-App: true

{"code":"78249015","device_name":"Android device","platform":"android"}
```

On success, the response contains a signed JWT, `pair_id`, and `ver`. Supported token response fields include `token`, `jwt`, and `access_token`.

## Authenticated requests

Protected HTTP and WebSocket requests must include:

```http
Authorization: Bearer <jwt>
is_app: true
X-Is-App: true
```

The JWT uses HS256 and contains the current pair identifier and version. If its signature is invalid or its version is stale, the server responds with `401 Unauthorized`. Re-pair from the desktop dashboard to issue a fresh token.

The server stores signing state in `pair_auth.json` under the user's configuration directory. The Android companion should keep its token in encrypted storage and omit stale Authorization headers from `POST /pair`.

See [Device Apps API](DEVICE_APPS_API.md) and [Subnet Discovery](SUBNET_DISCOVERY_PROTOCOL.md) for additional authenticated request flows.
