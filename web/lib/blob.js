import { clearSession, token } from "./api";

export function imageTarName(repo, tag, platform) {
  const raw = platform ? `${repo || "image"}_${tag || "latest"}_${platform}` : `${repo || "image"}_${tag || "latest"}`;
  const safe = raw.replace(/[^A-Za-z0-9._-]+/g, "_").replace(/^_+|_+$/g, "");
  return `${safe || "image"}.tar`;
}

export async function download(path, filename) {
  const res = await fetch(`/backend${path}`, {
    headers: { Authorization: `Bearer ${token()}` },
  });
  const cached = res.headers.get("x-harbor-image") === "cached";
  await saveBlob(res, filename);
  return cached;
}

export async function downloadPost(path, body, filename) {
  const res = await fetch(`/backend${path}`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token()}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
  });
  return saveBlob(res, filename);
}

async function saveBlob(res, filename) {
  if (res.status === 401) {
    clearSession();
    window.location.href = "/";
    throw new Error("未登录");
  }
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data.error || "下载失败");
  }
  const blob = await res.blob();
  if (blob.size === 0) throw new Error("没有可下载的内容");
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}
