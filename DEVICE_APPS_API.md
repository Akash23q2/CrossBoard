# Device Apps API

CrossBoard accepts an installed-app list from the currently paired app device, caches it against that device's observed IP, and returns the cached list on demand. The cache is persisted with the paired-device state and remains available across server restarts. Pairing a different IP clears the old list; pairing the same IP retains it until the app uploads a replacement.

The app should upload its list after successfully pairing with `POST /device/pair`.

## Upload or replace the app list

`POST /device-apps` accepts a JSON array. The request source IP must match the active paired IP, and the app marker header is required.

### Request

```http
POST /device-apps HTTP/1.1
Host: crossboard-pc:5050
Content-Type: application/json; charset=utf-8
is_app: true
X-Device-UUID: optional-client-defined-identifier

[
  {
    "name": "WhatsApp",
    "package": "com.whatsapp",
    "icon": "UklGRuQBAABXRUJQVlA4TNgBAAAv..."
  },
  {
    "name": "Chrome",
    "package": "com.android.chrome",
    "icon": "UklGRkQBAABXRUJQVlA4IDgBAAAv..."
  }
]
```

`X-Device-UUID` is optional and is not used for authentication or identity verification. Pairing code plus the request's observed source IP identifies the active device. `name` and `package` are required non-empty strings; `icon` is an optional string (commonly a base64-encoded image). Unknown object fields and trailing JSON values are rejected. The body limit is 16 MiB.

Example:

```sh
curl -X POST \
  -H 'is_app: true' \
  -H 'Content-Type: application/json; charset=utf-8' \
  --data '[{"name":"Chrome","package":"com.android.chrome","icon":"..."}]' \
  http://crossboard-pc:5050/device-apps
```

### Success response

The response is `200 OK` with JSON metadata. `bytes_received` is the size of the received JSON request body in bytes.

```json
{
  "status": "ok",
  "message": "Device apps received successfully",
  "bytes_received": 68,
  "endpoint": "/device-apps"
}
```

The uploaded list replaces the previously cached list for this paired IP.

## Read the cached app list

`GET /device-apps` returns the cached JSON array. An empty `POST /device-apps` request is also supported as a query for clients that use POST for all device-app operations. Both require `is_app: true` and the paired source IP.

```http
GET /device-apps HTTP/1.1
Host: crossboard-pc:5050
is_app: true
```

Response (`200 OK`, `Content-Type: application/json; charset=utf-8`):

```json
[
  {
    "name": "Chrome",
    "package": "com.android.chrome",
    "icon": "UklGRkQBAABXRUJQVlA4IDgBAAAv..."
  }
]
```

If there is no cached list yet, the response body is `[]`.

## Errors

| Status | Meaning |
| --- | --- |
| `400 Bad Request` | `is_app: true` is missing, the peer IP cannot be determined, or the JSON list is invalid. |
| `403 Forbidden` | The request source IP is not the currently paired device IP. |
| `405 Method Not Allowed` | Method is not `GET` or `POST`. The `Allow` header is `GET, POST`. |
| `413 Content Too Large` | Upload body exceeds 16 MiB. |
| `415 Unsupported Media Type` | Non-empty POST body does not use `application/json`. |
| `500 Internal Server Error` | CrossBoard could not persist the updated app list. |

The route accepts `/device-apps` and `/device-apps/`. CrossBoard does not trust a forwarded IP header; it uses the network peer address. Devices behind the same NAT or proxy may therefore be indistinguishable if they share the same observed IP.
