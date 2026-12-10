import { describe, expect, it } from "vitest";

import { creationOptions, fromBase64Url, requestOptions, toBase64Url } from "./passkey";

describe("base64url", () => {
  it("round-trips arbitrary bytes without padding or URL-unsafe characters", () => {
    for (const length of [0, 1, 2, 3, 16, 31, 32, 65]) {
      const bytes = new Uint8Array(length).map((_, i) => (i * 37 + 251) % 256);
      const text = toBase64Url(bytes.buffer)!;
      expect(text).not.toMatch(/[+/=]/);
      expect(new Uint8Array(fromBase64Url(text))).toEqual(bytes);
    }
  });

  it("decodes what the server sends", () => {
    expect(new Uint8Array(fromBase64Url("-_8"))).toEqual(new Uint8Array([251, 255]));
    expect(toBase64Url(null)).toBeUndefined();
  });
});

describe("WebAuthn options", () => {
  it("turns the server's JSON into binary fields", () => {
    const created = creationOptions({
      publicKey: {
        challenge: "AQID",
        rp: { id: "mail.test", name: "Mailsail" },
        user: { id: "BAUG", name: "ana@example.com", displayName: "Ana" },
        pubKeyCredParams: [{ type: "public-key", alg: -7 }],
        excludeCredentials: [{ id: "BwgJ", type: "public-key" }],
      },
    }).publicKey!;
    expect(new Uint8Array(created.challenge as ArrayBuffer)).toEqual(new Uint8Array([1, 2, 3]));
    expect(new Uint8Array(created.user.id as ArrayBuffer)).toEqual(new Uint8Array([4, 5, 6]));
    expect(new Uint8Array(created.excludeCredentials![0]!.id as ArrayBuffer)).toEqual(new Uint8Array([7, 8, 9]));

    const requested = requestOptions({ publicKey: { challenge: "AQID", rpId: "mail.test" } }).publicKey!;
    expect(new Uint8Array(requested.challenge as ArrayBuffer)).toEqual(new Uint8Array([1, 2, 3]));
    expect(requested.allowCredentials).toBeUndefined();
  });
});
