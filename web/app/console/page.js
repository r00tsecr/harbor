"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { TOKEN_KEY, api, token } from "../../lib/api";

const SOURCES = [
  { id: "shodan", label: "Shodan" },
  { id: "fofa", label: "FOFA", email: true },
  { id: "hunter", label: "Hunter" },
];

const emptyCreds = {
  shodan: { apikey: "", query: "" },
  fofa: { apikey: "", email: "", query: "" },
  hunter: { apikey: "", query: "" },
};

export default function ConsolePage() {
  const router = useRouter();
  const [ready, setReady] = useState(false);
  const [query, setQuery] = useState("");
  const [items, setItems] = useState([]);
  const [banner, setBanner] = useState("");
  const [bannerBad, setBannerBad] = useState(false);
  const [detail, setDetail] = useState(null);
  const [harborURL, setHarborURL] = useState("");
  const [creds, setCreds] = useState(emptyCreds);
  const [preview, setPreview] = useState([]);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!token()) {
      router.replace("/");
      return;
    }
    setReady(true);
    load("").catch((err) => note(err.message, true));
  }, [router]);

  function note(message, bad) {
    setBanner(message || "");
    setBannerBad(Boolean(bad));
  }

  async function load(q) {
    const data = await api(`/api/assets?q=${encodeURIComponent(q)}`);
    setItems(data.items || []);
  }

  async function onSearch(event) {
    event.preventDefault();
    try {
      await load(query.trim());
      note("", false);
    } catch (err) {
      note(err.message, true);
    }
  }

  async function onCollect(event) {
    event.preventDefault();
    setBusy(true);
    try {
      const data = await api("/api/collect", {
        method: "POST",
        body: JSON.stringify({ harbor_url: harborURL }),
      });
      note(`已采集 ${data.items?.length || 0} 个仓库`, false);
      await load(query.trim());
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function downloadTemplate() {
    try {
      const res = await fetch("/backend/api/import/template", {
        headers: { Authorization: `Bearer ${token()}` },
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        throw new Error(data.error || "模板下载失败");
      }
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = "harbor-import-template.csv";
      document.body.appendChild(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(url);
      note("已开始下载 CSV 导入模板", false);
    } catch (err) {
      note(err.message, true);
    }
  }

  async function onCSV(event) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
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
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || "CSV 导入失败");
      note(`已导入 ${data.items?.length || 0} 条`, false);
      await load(query.trim());
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  function setCred(source, field, value) {
    setCreds((prev) => ({ ...prev, [source]: { ...prev[source], [field]: value } }));
  }

  async function searchVendor(event, source) {
    event.preventDefault();
    setBusy(true);
    try {
      const cred = creds[source];
      const data = await api("/api/import/search", {
        method: "POST",
        body: JSON.stringify({
          source,
          apikey: cred.apikey,
          email: cred.email || "",
          query: cred.query,
        }),
      });
      const rows = (data.items || []).map((item) => ({ ...item, checked: false }));
      setPreview(rows);
      note(rows.length ? `预览 ${rows.length} 条，勾选后导入` : "没有匹配结果", rows.length === 0);
    } catch (err) {
      setPreview([]);
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  function toggle(index) {
    setPreview((rows) => rows.map((row, i) => (i === index ? { ...row, checked: !row.checked } : row)));
  }

  async function importChecked() {
    const chosen = preview.filter((row) => row.checked).map(({ harbor_url, company, domains, source }) => ({
      harbor_url,
      company: company || "",
      domains: domains || [],
      source: source || "",
    }));
    if (chosen.length === 0) {
      note("请先勾选要导入的记录", true);
      return;
    }
    setBusy(true);
    try {
      const data = await api("/api/import/selected", {
        method: "POST",
        body: JSON.stringify({ items: chosen }),
      });
      note(`已导入勾选的 ${data.items?.length || 0} 个仓库`, false);
      setPreview([]);
      await load(query.trim());
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function openDetail(id, tag) {
    try {
      const data = await api(`/api/assets/${id}/detail?tag=${encodeURIComponent(tag)}`);
      setDetail(data);
      note("", false);
    } catch (err) {
      note(err.message, true);
    }
  }

  async function downloadTag(id, tag) {
    try {
      const res = await fetch(`/backend/api/assets/${id}/download?tag=${encodeURIComponent(tag)}`, {
        headers: { Authorization: `Bearer ${token()}` },
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        throw new Error(data.error || "下载失败");
      }
      const blob = await res.blob();
      if (blob.size === 0) throw new Error("没有可下载的内容");
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = `${tag}.manifest`;
      document.body.appendChild(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(url);
      note("已开始下载", false);
    } catch (err) {
      note(err.message, true);
    }
  }

  function logout() {
    sessionStorage.removeItem(TOKEN_KEY);
    router.replace("/");
  }

  if (!ready) {
    return (
      <main className="login-screen">
        <p>正在打开控制台</p>
      </main>
    );
  }

  return (
    <>
      <header className="topbar">
        <h1>Harbor 资产测绘</h1>
        <button type="button" onClick={logout}>退出</button>
      </header>
      <main className="page">
        {banner ? <p className={bannerBad ? "banner bad" : "banner ok"} role="alert">{banner}</p> : null}
        <section className="panel">
          <h2>检索</h2>
          <form className="search-row" onSubmit={onSearch}>
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="搜索仓库、公司、域名、标签"
              aria-label="搜索"
            />
            <button type="submit">搜索</button>
          </form>
        </section>

        <section className="panel">
          <h2>已保存资产</h2>
          {items.length === 0 ? <p className="empty">暂无匹配的资产</p> : (
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>Harbor URL</th>
                    <th>仓库名称</th>
                    <th>关联公司</th>
                    <th>关联域名</th>
                    <th>项目是否公开</th>
                    <th>是否私有开发</th>
                    <th>仓库大小</th>
                    <th>拉取次数</th>
                    <th>标签名称</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((item) => (
                    <tr key={item.id}>
                      <td>{item.harbor_url}</td>
                      <td>{item.repo_name}</td>
                      <td>{item.company || "—"}</td>
                      <td>{(item.domains || []).join("、") || "—"}</td>
                      <td>{item.public ? "是" : "否"}</td>
                      <td>{item.private_dev ? "是" : "否"}</td>
                      <td>{item.size_magnitude} {item.size_unit}</td>
                      <td>{item.pull_count}</td>
                      <td>
                        {(item.tags || []).map((tag) => (
                          <div className="tag-line" key={tag.name}>
                            <span>{tag.name}</span>
                            <button type="button" className="ghost" onClick={() => openDetail(item.id, tag.name)}>详情</button>
                            {tag.jump_url ? (
                              <a className="ghost" href={tag.jump_url} target="_blank" rel="noreferrer">跳转</a>
                            ) : null}
                            <button type="button" className="ghost" onClick={() => downloadTag(item.id, tag.name)}>下载</button>
                          </div>
                        ))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>

        {detail ? (
          <section className="panel">
            <h2>标签详情</h2>
            <dl>
              <dt>标签名称</dt><dd>{detail.tag}</dd>
              <dt>仓库名称</dt><dd>{detail.repo_name}</dd>
              <dt>摘要</dt><dd>{detail.digest}</dd>
              <dt>大小（字节）</dt><dd>{detail.size}</dd>
              <dt>类型</dt><dd>{detail.media_type}</dd>
              <dt>推送时间</dt><dd>{detail.push_time}</dd>
            </dl>
          </section>
        ) : null}

        <section className="panel">
          <h2>采集 Harbor</h2>
          <form className="inline" onSubmit={onCollect}>
            <input
              value={harborURL}
              onChange={(event) => setHarborURL(event.target.value)}
              placeholder="https://harbor.example.com"
              aria-label="Harbor URL"
              required
            />
            <button type="submit" disabled={busy}>采集</button>
          </form>
        </section>

        <section className="panel">
          <h2>CSV 导入</h2>
          <div className="inline">
            <button type="button" onClick={downloadTemplate}>下载CSV导入模板</button>
            <label>
              上传 CSV
              <input type="file" accept=".csv,text/csv" onChange={onCSV} />
            </label>
          </div>
        </section>

        <section className="panel">
          <h2>外部数据源</h2>
          <div className="sources">
            {SOURCES.map((source) => (
              <form className="source" key={source.id} onSubmit={(event) => searchVendor(event, source.id)}>
                <h3>{source.label}</h3>
                <label>
                  API Key
                  <input
                    type="password"
                    value={creds[source.id].apikey}
                    onChange={(event) => setCred(source.id, "apikey", event.target.value)}
                    autoComplete="off"
                    required
                  />
                </label>
                {source.email ? (
                  <label>
                    Email
                    <input
                      type="email"
                      value={creds[source.id].email}
                      onChange={(event) => setCred(source.id, "email", event.target.value)}
                      autoComplete="off"
                      required
                    />
                  </label>
                ) : null}
                <label>
                  查询
                  <input
                    value={creds[source.id].query}
                    onChange={(event) => setCred(source.id, "query", event.target.value)}
                    placeholder='app="Harbor"'
                  />
                </label>
                <button type="submit" disabled={busy}>搜索</button>
              </form>
            ))}
          </div>
          {preview.length > 0 ? (
            <>
              <ul className="checks">
                {preview.map((row, index) => (
                  <li key={`${row.harbor_url}-${index}`}>
                    <input type="checkbox" checked={row.checked} onChange={() => toggle(index)} aria-label={`勾选 ${row.harbor_url}`} />
                    <span>{row.harbor_url}{row.company ? ` · ${row.company}` : ""}</span>
                  </li>
                ))}
              </ul>
              <button type="button" onClick={importChecked} disabled={busy}>导入勾选</button>
            </>
          ) : null}
        </section>
      </main>
    </>
  );
}
