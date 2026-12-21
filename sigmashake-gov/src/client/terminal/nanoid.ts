const ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-";

export function nanoid(size = 21): string {
  const bytes = crypto.getRandomValues(new Uint8Array(size));
  let id = "";
  for (let i = 0; i < size; i++) {
    // biome-ignore lint/style/noNonNullAssertion: index is bounded
    id += ALPHABET[bytes[i]! & 63]!;
  }
  return id;
}
