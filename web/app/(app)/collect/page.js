"use client";

import { useState } from "react";
import Link from "next/link";
import { api } from "../../../lib/api";
import PageHeader from "../../../components/page-header";

export default function CollectPage() {
  const [harborURL, setHarborURL] = useState("");
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);
  const [count, setCount] = useState(0);

  async function onSubmit(event) {
    event.preventDefault();
    setBusy(true);
    try {
      const data = await api("/api/sync", {
        method: "POST",
        body: JSON.stringify({ items: [{ harbor_url: harborURL }] }),
      });
      setCount(data.queued || 0);
      setBanner(`已加入队列 ${data.queued || 0} 个，跳过 ${data.skipped || 0} 个`);
      setBad(false);
    } catch (err) {
      setBanner(err.message);
      setBad(true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <PageHeader
        title="采集"
        lead="给定 Harbor 地址后加入同步队列。队列同时读取最多 16 个 Harbor 的公开接口，并把仓库、公司、域名、公开性、大小、拉取次数和标签写回资产列表。"
      />
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      <section className="panel">
        <form className="form-stack" onSubmit={onSubmit}>
          <label>
            Harbor URL
            <input
              value={harborURL}
              onChange={(event) => setHarborURL(event.target.value)}
              placeholder="https://harbor.example.com"
              aria-label="Harbor URL"
              required
            />
          </label>
          <p className="hint">关联公司来自证书主体或备案查询。公开项目可下载为 docker load 可用的 tar。</p>
          <div className="actions">
            <button type="submit" disabled={busy}>加入同步队列</button>
            {count > 0 ? <Link href="/assets">查看资产</Link> : null}
          </div>
        </form>
      </section>
    </>
  );
}
