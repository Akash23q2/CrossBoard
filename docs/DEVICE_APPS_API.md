# Device Apps API

The paired Android app can upload its installed-app list to CrossBoard for desktop app control. Pair with `POST /pair` first; every endpoint in this document requires a valid Bearer JWT and both app marker headers.

## Authentication

Send these headers on every request:

```http
Authorization: Bearer <jwt>
is_app: true
X-Is-App: true
```

The server validates the JWT signature and confirms its `ver` claim matches the current pairing version. Pairing again revokes previous tokens. A missing, invalid, or revoked token returns `401 Unauthorized`.

## Upload or replace the app list

`POST /device-apps` accepts a JSON array. `name` and `package` are required non-empty strings; `icon` is optional (commonly a base64-encoded image). Unknown object fields and trailing JSON values are rejected. The body limit is 16 MiB.

```http
POST /device-apps HTTP/1.1
Host: crossboard-pc:5050
Authorization: Bearer <jwt>
is_app: true
X-Is-App: true
Content-Type: application/json; charset=utf-8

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

The same handler is available at `POST /cast/apps-info`. An empty POST body is treated as a request to read the cached list.

Success is `200 OK` with JSON metadata; `bytes_received` is the request body size in bytes:

```json
{
  "status": "ok",
  "message": "Device apps received successfully",
  "bytes_received": 68,
  "endpoint": "/device-apps"
}
```

## Read the cached app list

`GET /device-apps` returns the cached JSON array. If no list has been uploaded, the response is `[]`.

```http
GET /device-apps HTTP/1.1
Host: crossboard-pc:5050
Authorization: Bearer <jwt>
is_app: true
X-Is-App: true
```

## Refresh the cast window from the phone

Use **Refresh from phone** in the local cast window to ask the currently paired Android device for its latest installed-app list. CrossBoard sends an authenticated `GET /device-apps` to the phone's saved private IP and listening port, with the current pairing JWT and both app marker headers. The Android service must rescan installed apps when this request arrives and return the resulting JSON array using the same `name`, `package`, and optional `icon` schema shown above. CrossBoard validates and persists that response before updating the cast window.

The cast window refresh action is local-only. Its internal `POST /apps-manager/refresh-apps` route returns `502 Bad Gateway` with an error message if there is no paired device, the device is unreachable, the request is unauthorized, or the response is invalid. The request has the configured device-request timeout and a 16 MiB response limit.

## Errors

| Status | Meaning |
| --- | --- |
| `400 Bad Request` | The JSON list is invalid or contains missing required fields. |
| `401 Unauthorized` | The Bearer token is missing, invalid, or revoked. |
| `405 Method Not Allowed` | Method is not `GET` or `POST`. The `Allow` header is `GET, POST`. |
| `413 Content Too Large` | Upload body exceeds 16 MiB. |
| `415 Unsupported Media Type` | Non-empty POST body does not use `application/json`. |
| `500 Internal Server Error` | CrossBoard could not persist the updated app list. |
