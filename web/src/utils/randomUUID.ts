export function randomUUID(): string {
  if (typeof crypto.randomUUID === "function") return crypto.randomUUID();

  // LAN HTTP exposes getRandomValues but not randomUUID. Set the UUIDv4
  // version and variant bits, leaving the other 122 bits random.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6]! & 0x0f) | 0x40;
  bytes[8] = (bytes[8]! & 0x3f) | 0x80;

  let id = "";
  for (let i = 0; i < bytes.length; i++) {
    if (i === 4 || i === 6 || i === 8 || i === 10) id += "-";
    id += bytes[i]!.toString(16).padStart(2, "0");
  }
  return id;
}
