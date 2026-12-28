const encoder = new TextEncoder();

// The most rounds that Workers allow.
const PASSCODE_ROUNDS = 100_000;

function base64url(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replaceAll("=", "");
}

/** randomName is unguessable text for an address: 22 letters of 128 random bits, or more for a key. */
export function randomName(bytes = 16): string {
  return base64url(crypto.getRandomValues(new Uint8Array(bytes)));
}

export async function sha256(text: string): Promise<string> {
  return base64url(new Uint8Array(await crypto.subtle.digest("SHA-256", encoder.encode(text))));
}

/** sameText compares without telling by its time how much is right. */
export async function sameText(a: string, b: string): Promise<boolean> {
  const [x, y] = await Promise.all([a, b].map((s) => crypto.subtle.digest("SHA-256", encoder.encode(s))));
  return crypto.subtle.timingSafeEqual(x!, y!);
}

async function keyed(secret: string, text: string): Promise<Uint8Array> {
  const key = await crypto.subtle.importKey("raw", encoder.encode(secret), { name: "HMAC", hash: "SHA-256" }, false, [
    "sign",
  ]);
  return new Uint8Array(await crypto.subtle.sign("HMAC", key, encoder.encode(text)));
}

export async function keyedHash(secret: string, text: string): Promise<string> {
  return base64url(await keyed(secret, text));
}

export async function hashPasscode(secret: string, passcode: string, salt: string): Promise<string> {
  const key = await crypto.subtle.importKey("raw", await keyed(secret, `passcode:${passcode}`), "PBKDF2", false, [
    "deriveBits",
  ]);
  const bits = await crypto.subtle.deriveBits(
    { name: "PBKDF2", hash: "SHA-256", salt: encoder.encode(salt), iterations: PASSCODE_ROUNDS },
    key,
    256,
  );
  return base64url(new Uint8Array(bits));
}
