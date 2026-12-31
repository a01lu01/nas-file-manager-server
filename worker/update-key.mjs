import assert from "node:assert/strict";

export const internalKey = "xfmet2I6izYoSvdX0IMzO_XDc_Hdaioi-bPycGXTjyw";

export function releaseKey() {
  const value = process.env.NFM_RELEASE_UPDATE_PUBLIC_KEY ?? "";
  const raw = Buffer.from(value, "base64url");
  assert(raw.length === 32 && raw.toString("base64url") === value && value !== internalKey,
    "Set NFM_RELEASE_UPDATE_PUBLIC_KEY to a separate raw Ed25519 public key (base64url, no padding)");
  return value;
}
