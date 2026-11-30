# Dynamic responses are sent with Cache-Control: no-store

On Linux, Wails serves the UI through the custom `wails://` URI scheme in WebKitGTK. WebKit's memory cache treats subresource responses (including the XMLHttpRequest that HTMX uses) from non-HTTP schemes as fresh forever when they carry no `Cache-Control` header. It keeps one entry per URL and reuses it while the request headers are identical. Measured in a minimal Wails app, repeated XHR GETs returned the same body forever without the header, and a new body each time with `no-store` or `no-cache`.

In Alexandria this froze the Daily Review (the "Próxima" link is always a boosted `GET /review` from `/review/answer`, so the WebView kept showing the first Question) and showed stale tabs ("Para hoje 12" instead of 11, a Continuity badge that did not reset).

## Decision

`Server.ServeHTTP` sets `Cache-Control: no-store` on every response before routing, except for `/static/` assets, which stay cacheable. A handler may override it: library attachments set `no-cache`.

## Considered Options

- **`htmx.config.getCacheBusterParam`**: rejected. It only covers HTMX requests, and it hides the root cause instead of telling the WebView not to reuse the response.

## Consequences

- Every screen is fetched from the local Go server each time. The cost is negligible for a local handler.
- New handlers get the right behaviour without remembering a header.
