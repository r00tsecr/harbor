const MB = 1024 * 1024;
const GB = 1024 * MB;

export function formatBytes(bytes) {
  const n = Number(bytes);
  if (!Number.isFinite(n) || n < 0) return "";
  const unit = n >= GB ? "GB" : "MB";
  const rounded = Math.round((n / (unit === "GB" ? GB : MB)) * 100) / 100;
  return `${rounded} ${unit}`;
}

export function formatTime(value) {
  const text = String(value || "").trim();
  const match = /^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2})/.exec(text);
  if (match) return `${match[1]} ${match[2]}`;
  return text;
}
