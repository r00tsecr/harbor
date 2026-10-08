"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { api } from "../lib/api";
import PageHeader from "./page-header";

const KEY_FIELD = {
  shodan: "shodan_apikey_set",
  fofa: "fofa_apikey_set",
  hunter: "hunter_apikey_set",
};

export default function VendorPage({ source, title, lead, placeholder, hint, email, embedded, onImported }) {
  const [query, setQuery] = useState("");
  const [apikey, setApikey] = useState("");
  const [mail, setMail] = useState("");
  const [configured, setConfigured] = useState(false);
  const [rows, setRows] = useState([]);
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api("/api/settings")
      .then((data) => {
        const keyReady = Boolean(data[KEY_FIELD[source]]);
        const mailReady = !email || Boolean(data.fofa_email_set || data.fofa_email);
        setConfigured(keyReady && mailReady);
      })
      .catch((err) => {
        setBanner(err.message);
        setBad(true);
      });
  }, [source, email]);

  function note(message, isBad) {
    setBanner(message || "");
    setBad(Boolean(isBad));
  }

  async function onSearch(event) {
    event.preventDefault();
    setBusy(true);
    try {
      const data = await api("/api/import/search", {
        method: "POST",
        body: JSON.stringify({
          source,
          apikey: apikey.trim(),
          email: mail.trim(),
          query: query.trim(),
        }),
      });
      const items = (data.items || []).map((item) => ({ ...item, checked: false }));
      setRows(items);
      note(items.length ? `预览 ${items.length} 条，勾选后导入` : "没有匹配结果", items.length === 0);
    } catch (err) {
      setRows([]);
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  function toggle(index) {
    setRows((list) => list.map((row, i) => (i === index ? { ...row, checked: !row.checked } : row)));
  }

  async function importChecked() {
    const chosen = rows.filter((row) => row.checked).map(({ harbor_url, company, domains, source: hitSource }) => ({
      harbor_url,
      company: company || "",
      domains: domains || [],
      source: hitSource || source,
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
      setRows([]);
      if (onImported) onImported();
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      {embedded ? (
        <>
          <h2>{title}</h2>
          {lead ? <p className="lead">{lead}</p> : null}
        </>
      ) : <PageHeader title={title} lead={lead} />}
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      {!configured ? (
        <p className="banner">
          设置里还没有可用凭据。可以先<Link href="/settings">打开设置</Link>，或在下方临时填写。
        </p>
      ) : (
        <p className="hint">将使用设置中已保存的凭据。临时填写会覆盖这一次请求。</p>
      )}
      <section className="panel">
        <form className="form-stack" onSubmit={onSearch}>
          <label>
            查询
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={placeholder}
              aria-label="查询"
            />
          </label>
          <p className="hint">{hint}</p>
          <details className="override">
            <summary>临时填写凭据</summary>
            <div className="form-stack">
              <label>
                API Key
                <input type="password" value={apikey} onChange={(event) => setApikey(event.target.value)} autoComplete="off" />
              </label>
              {email ? (
                <label>
                  Email
                  <input type="email" value={mail} onChange={(event) => setMail(event.target.value)} autoComplete="off" />
                </label>
              ) : null}
            </div>
          </details>
          <div className="actions">
            <button type="submit" disabled={busy}>搜索</button>
          </div>
        </form>
        {rows.length > 0 ? (
          <>
            <ul className="checks">
              {rows.map((row, index) => (
                <li key={`${row.harbor_url}-${index}`}>
                  <input
                    type="checkbox"
                    checked={row.checked}
                    onChange={() => toggle(index)}
                    aria-label={`勾选 ${row.harbor_url}`}
                  />
                  <span>{row.harbor_url}{row.company ? ` · ${row.company}` : ""}</span>
                </li>
              ))}
            </ul>
            <button type="button" onClick={importChecked} disabled={busy}>导入勾选</button>
          </>
        ) : null}
      </section>
    </>
  );
}
