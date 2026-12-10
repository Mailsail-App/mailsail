// WebAuthn ↔ JSON conversion. The server speaks the standard JSON form
// (base64url for every binary field); browsers want ArrayBuffers. Done by
// hand rather than with parseCreationOptionsFromJSON / toJSON so that older
// Safari versions work too.
import { api, type Credential, type Session } from "./api";

export function fromBase64Url(value: string): ArrayBuffer {
  const base64 = value.replace(/-/g, "+").replace(/_/g, "/");
  const binary = atob(base64.padEnd(Math.ceil(base64.length / 4) * 4, "="));
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes.buffer;
}

export function toBase64Url(buffer: ArrayBuffer | null): string | undefined {
  if (buffer === null) return undefined;
  let binary = "";
  for (const byte of new Uint8Array(buffer)) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

interface DescriptorJSON {
  id: string;
  type: "public-key";
  transports?: AuthenticatorTransport[];
}

interface CreationJSON {
  publicKey: Omit<PublicKeyCredentialCreationOptions, "challenge" | "user" | "excludeCredentials"> & {
    challenge: string;
    user: { id: string; name: string; displayName: string };
    excludeCredentials?: DescriptorJSON[];
  };
}

interface RequestJSON {
  publicKey: Omit<PublicKeyCredentialRequestOptions, "challenge" | "allowCredentials"> & {
    challenge: string;
    allowCredentials?: DescriptorJSON[];
  };
}

const descriptors = (list?: DescriptorJSON[]) => list?.map((d) => ({ ...d, id: fromBase64Url(d.id) }));

export function creationOptions(json: CreationJSON): CredentialCreationOptions {
  const pk = json.publicKey;
  return {
    publicKey: {
      ...pk,
      challenge: fromBase64Url(pk.challenge),
      user: { ...pk.user, id: fromBase64Url(pk.user.id) },
      excludeCredentials: descriptors(pk.excludeCredentials),
    },
  };
}

export function requestOptions(json: RequestJSON): CredentialRequestOptions {
  const pk = json.publicKey;
  return {
    publicKey: { ...pk, challenge: fromBase64Url(pk.challenge), allowCredentials: descriptors(pk.allowCredentials) },
  };
}

export function credentialToJSON(cred: PublicKeyCredential) {
  const base = { id: cred.id, rawId: toBase64Url(cred.rawId), type: cred.type, clientExtensionResults: {} };
  const r = cred.response;
  if (r instanceof AuthenticatorAttestationResponse) {
    return {
      ...base,
      response: {
        clientDataJSON: toBase64Url(r.clientDataJSON),
        attestationObject: toBase64Url(r.attestationObject),
        transports: r.getTransports?.() ?? [],
      },
    };
  }
  const a = r as AuthenticatorAssertionResponse;
  return {
    ...base,
    response: {
      clientDataJSON: toBase64Url(a.clientDataJSON),
      authenticatorData: toBase64Url(a.authenticatorData),
      signature: toBase64Url(a.signature),
      userHandle: toBase64Url(a.userHandle),
    },
  };
}

export const passkeysSupported = () => typeof window !== "undefined" && "PublicKeyCredential" in window;

export async function signInWithPasskey(): Promise<Session> {
  const options = await api<RequestJSON>("POST", "/auth/passkey/begin");
  const cred = (await navigator.credentials.get(requestOptions(options))) as PublicKeyCredential;
  return api<Session>("POST", "/auth/passkey/finish", { credential: credentialToJSON(cred) });
}

export async function registerPasskey(name: string): Promise<Credential> {
  const options = await api<CreationJSON>("POST", "/account/passkeys/begin");
  const cred = (await navigator.credentials.create(creationOptions(options))) as PublicKeyCredential;
  return api<Credential>("POST", "/account/passkeys/finish", { name, credential: credentialToJSON(cred) });
}
