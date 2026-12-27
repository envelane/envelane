# Verify an Envelane webhook

Use Node.js 22+ and the signing secret returned when you register the webhook.
Pass Node's lowercase request headers and the original request body as a
`Buffer` **before** parsing JSON. Even removing a newline changes the signature.

```js
import { verifyWebhook } from "./verify.mjs";

// Inside your HTTP handler, after reading the request with a body size limit
if (!verifyWebhook(req.headers, rawBody, process.env.ENVELANE_WEBHOOK_SECRET)) {
  res.writeHead(401).end("Invalid webhook signature");
  return;
}
const event = JSON.parse(rawBody.toString("utf8"));
```

The verifier checks `X-Envelane-Timestamp` (Unix seconds) within ±300 seconds
and compares `X-Envelane-Signature-256` with `sha256=<hex>` in constant time
for equal-length values. HMAC-SHA256 covers `<timestamp>.<raw_body>`.
During secret rotation, either comma-separated signature may match.
Deduplicate deliveries by `X-Envelane-Delivery-Id` before applying side effects.

Run `node --test verify.test.mjs` here. No packages to install.
