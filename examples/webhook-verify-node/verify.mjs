import { createHmac, timingSafeEqual } from "node:crypto";

export function verifyWebhook(headers, rawBody, secret) {
  const ts = headers["x-envelane-timestamp"];
  const header = headers["x-envelane-signature-256"];
  if (typeof ts !== "string" || !/^\d+$/.test(ts) ||
      Math.abs(Date.now() / 1000 - Number(ts)) > 300) return false;
  if (typeof header !== "string" || !secret || !Buffer.isBuffer(rawBody)) return false;

  const digest = createHmac("sha256", secret).update(ts + ".").update(rawBody).digest("hex");
  const expected = Buffer.from("sha256=" + digest);
  return header.split(",").some((sig) => {
    const candidate = Buffer.from(sig.trim());
    return candidate.length === expected.length && timingSafeEqual(candidate, expected);
  });
}
