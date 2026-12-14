import { describe, expect, it } from "vitest";

import { fromBase64URL, sameKey } from "./webpush";

describe("web push keys", () => {
  it("decodes base64url without padding", () => {
    expect(Array.from(fromBase64URL("_-8"))).toEqual([255, 239]);
    expect(Array.from(fromBase64URL("AQID"))).toEqual([1, 2, 3]);
  });

  it("compares a subscription's server key", () => {
    const sub = (key: ArrayBuffer | null) => ({ options: { applicationServerKey: key } }) as unknown as PushSubscription;
    expect(sameKey(sub(new Uint8Array([1, 2, 3]).buffer), new Uint8Array([1, 2, 3]))).toBe(true);
    expect(sameKey(sub(new Uint8Array([1, 2, 4]).buffer), new Uint8Array([1, 2, 3]))).toBe(false);
    expect(sameKey(sub(null), new Uint8Array([1]))).toBe(false);
  });
});
