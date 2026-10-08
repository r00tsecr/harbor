"use client";

import { useState } from "react";
import { clearSession, token } from "../lib/api";
import { download } from "../lib/blob";

export default function CsvImport({ onImported }) {
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);
  const [fileName, setFileName] = useState("");

  function note(message, isBad) {
    setBanner(message || "");
    setBad(Boolean(isBad));
  }

  async function onTemplate() {
    try {
      await download("/api/import/template", "harbor-import-template.csv");
      note("已开始下载 CSV 模板", false);
    } catch (err) {
      note(err.message, true);
    }
  }

  async function onCSV(event) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    setFileName(file.name);
    setBusy(true);
    try {
      const text = await file.text();
      const res = await fetch("/backend/api/import/csv", {
        method: "POST",
        headers: {
          Authorization: `Bearer ${token()}`,
          "Content-Type": "text/csv; charset=utf-8",
        },
        body: text,
      });
      if (res.status === 401) {
        clearSession();
        window.location.href = "/";
        return;
      }
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || "CSV 导入失败");
      note(`已导入 ${data.items?.length || 0} 条`, false);
      if (onImported) onImported();
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="form-stack">
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      <div>
        <h3>1. 下载模板</h3>
        <p className="hint">关联域名和标签用 | 分隔。大小单位填写 MB 或 GB。是否私有开发留空时，非公开项目记为是。</p>
        <button type="button" onClick={onTemplate}>下载 CSV 模板</button>
      </div>
      <div>
        <h3>2. 上传文件</h3>
        <label className="file-pick">
          <input type="file" accept=".csv,text/csv" onChange={onCSV} disabled={busy} />
          <span>选择 CSV</span>
          <em>{fileName || "未选择文件"}</em>
        </label>
      </div>
    </div>
  );
}
