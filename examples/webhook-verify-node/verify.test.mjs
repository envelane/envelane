import assert from "node:assert/strict";
import { test } from "node:test";
import { verifyWebhook } from "./verify.mjs";

const timestamp = "x-envelane-timestamp";
const signature = "x-envelane-signature-256";
const body = Buffer.from('{"subject":"café"}\n');
const secret = "example-secret";
// Independent OpenSSL HMAC of 1750000000. followed by the UTF-8 body, including LF.
const mac = "sha256=3e72af64b36a44eb7f2a3f9039c50b8a891143f75dbf2ef88304867b25714b57";
const headers = { [timestamp]: "1750000000", [signature]: mac };
const now = Number(headers[timestamp]) * 1000;

test("verifies the original bytes and either signature during rotation", (t) => {
  t.mock.method(Date, "now", () => now);
  const other = "sha256=" + "0".repeat(64);
  for (const value of [mac, mac + "," + other, other + ", " + mac]) {
    assert.equal(verifyWebhook({ ...headers, [signature]: value }, body, secret), true);
  }
  assert.equal(verifyWebhook(headers, body.subarray(0, -1), secret), false);
  assert.equal(verifyWebhook(headers, body, "wrong"), false);
  assert.equal(verifyWebhook(headers, body, ""), false);
  for (const value of [undefined, other, mac.slice(7), mac + "0"]) {
    assert.equal(verifyWebhook({ ...headers, [signature]: value }, body, secret), false);
  }
  for (const value of [undefined, "invalid", "1750000001"]) {
    assert.equal(verifyWebhook({ ...headers, [timestamp]: value }, body, secret), false);
  }
});

test("accepts exactly five minutes of clock skew in either direction", (t) => {
  let offset;
  t.mock.method(Date, "now", () => now + offset);
  for (offset of [-300001, -300000, 300000, 300001]) {
    assert.equal(verifyWebhook(headers, body, secret), Math.abs(offset) === 300000);
  }
});
