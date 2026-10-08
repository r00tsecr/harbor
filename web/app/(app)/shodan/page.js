"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { api } from "../../../lib/api";
import { downloadPost } from "../../../lib/blob";
import PageHeader from "../../../components/page-header";
import { CountPanel, TrendPanel, StreamPanel } from "../../../components/shodan-modes";

const MODES = [
  ["search", "检索"],
  ["count", "统计"],
  ["trends", "趋势"],
  ["stream", "实时流"],
];

const ROW_PAGE = 20;
const BATCH = 100;
const MAX_BATCH = 5;

export default function ShodanPage() {
  const [mode, setMode] = useState("search");
  const [query, setQuery] = useState("");
  const [applied, setApplied] = useState("");
  const [rowPage, setRowPage] = useState(1);
  const [batchPage, setBatchPage] = useState(0);
  const [total, setTotal] = useState(0);
  const [batchItems, setBatchItems] = useState([]);
  const [checked, setChecked] = useState({});
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);
  const [detail, setDetail] = useState(null);

  useEffect(() => {
    document.title = "Shodan 测绘 · Harbor 资产测绘";
  }, []);

  const offset = batchItems.length ? ((rowPage - 1) * ROW_PAGE) % BATCH : 0;
  const items = batchItems.slice(offset, offset + ROW_PAGE);
  const harborCount = items.filter((item) => item.harbor).length;
  const selected = items.filter((item) => item.harbor && checked[keyOf(item)]);
  const capped = Math.min(total, MAX_BATCH * BATCH);
  const uiPages = Math.max(1, Math.ceil(capped / ROW_PAGE) || 1);
  const from = items.length ? (rowPage - 1) * ROW_PAGE + 1 : 0;
  const to = items.length ? from + items.length - 1 : 0;

  function note(message, isBad) {
    setBanner(message || "");
    setBad(Boolean(isBad));
  }

  async function run(nextQuery, nextRowPage, fresh) {
    const q = nextQuery.trim();
    if (!q) {
      note("请填写查询", true);
      return;
    }
    const batch = batchForRow(nextRowPage);
    if (batch > MAX_BATCH) {
      note("一次只查看前 500 条，请缩小查询", true);
      return;
    }
    if (!fresh && batch === batchPage && applied === q) {
      setRowPage(nextRowPage);
      setChecked({});
      note("", false);
      return;
    }
    setBusy(true);
    if (fresh) {
      setApplied(q);
      setBatchItems([]);
      setTotal(0);
      setRowPage(1);
      setBatchPage(0);
      setChecked({});
    }
    try {
      const data = await api("/api/shodan/search", {
        method: "POST",
        body: JSON.stringify({ query: q, page: batch }),
      });
      setBatchItems(data.items || []);
      setBatchPage(data.page || batch);
      setTotal(data.total || 0);
      setApplied(data.query || q);
      setRowPage(nextRowPage);
      setChecked({});
      note("", false);
    } catch (err) {
      if (fresh) {
        setApplied("");
        setBatchItems([]);
        setTotal(0);
        setRowPage(1);
        setBatchPage(0);
      }
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function onSearch(event) {
    event.preventDefault();
    await run(query, 1, true);
  }

  function reset() {
    setQuery("");
    setApplied("");
    setRowPage(1);
    setBatchPage(0);
    setTotal(0);
    setBatchItems([]);
    setChecked({});
    note("", false);
  }

  function toggle(item) {
    const key = keyOf(item);
    setChecked((current) => ({ ...current, [key]: !current[key] }));
  }

  function selectHarbor() {
    const next = {};
    items.forEach((item) => {
      if (item.harbor) next[keyOf(item)] = true;
    });
    setChecked(next);
  }

  async function openDetail(item) {
    setBusy(true);
    try {
      const data = await api(`/api/shodan/host?ip=${encodeURIComponent(item.ip)}`);
      setDetail({ ...data, focusPort: item.port });
      note("", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function exportPage() {
    setBusy(true);
    try {
      await downloadPost("/api/shodan/export", { items }, "shodan-survey.csv");
      note("已导出本页结果", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function importHarbor() {
    if (selected.length === 0) {
      note("请先勾选 Harbor 结果", true);
      return;
    }
    setBusy(true);
    try {
      const data = await api("/api/shodan/enqueue", {
        method: "POST",
        body: JSON.stringify({
          items: selected.map((item) => ({ ip: item.ip, port: item.port })),
        }),
      });
      note(`已加入队列 ${data.queued || 0} 个，跳过 ${data.skipped || 0} 个`, false);
      setChecked({});
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  const canPrev = rowPage > 1;
  const canNext = rowPage < uiPages && batchForRow(rowPage + 1) <= MAX_BATCH;
  const range = items.length
    ? `第 ${from}–${to} 条，共 ${formatNum(total)} 条${total > MAX_BATCH * BATCH ? "，本次查看前 500 条" : ""}，本页 Harbor ${harborCount} 条`
    : `共 ${formatNum(total)} 条`;

  return (
    <>
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      {mode === "search" ? (
        <div className={applied ? "shodan-page" : "shodan-page is-idle"}>
          {applied ? (
            <div className="shodan-bar">
              <h1>Shodan 测绘</h1>
              <ModeTabs mode={mode} setMode={setMode} />
              <SearchForm query={query} setQuery={setQuery} busy={busy} onSearch={onSearch} onReset={reset} showReset />
            </div>
          ) : (
            <div className="shodan-hero">
              <div className="shodan-cluster">
                <h1>Shodan 测绘</h1>
                <p className="lead">检索、统计、趋势和实时流使用已保存的 Shodan 密钥。查询不限定产品。服务被识别为 Harbor 时，可以导入到资产库。</p>
                <ModeTabs mode={mode} setMode={setMode} />
                <SearchForm query={query} setQuery={setQuery} busy={busy} onSearch={onSearch} />
              </div>
            </div>
          )}
          {applied ? (
            <section className="panel table-panel">
              <div className="shodan-tools">
                <button type="button" className="ghost" onClick={exportPage} disabled={busy || items.length === 0}>导出</button>
                <button type="button" onClick={importHarbor} disabled={busy || selected.length === 0}>加入队列</button>
              </div>
              <p className="hint">每页 20 条。翻过当前这批结果时才再向 Shodan 请求下一页，最多查看前 500 条。加入队列前，服务端会再次核对端口，只有 Harbor 会进入同步。同步时不再请求测绘平台，一次最多 20 个。</p>
              {busy && items.length === 0 ? <p className="empty">正在搜索</p> : null}
              {!busy && items.length === 0 ? <p className="empty">没有匹配结果</p> : null}
              {items.length > 0 ? (
                <div className="repo-table-wrap">
                  <table className="repo-table">
                    <thead>
                      <tr>
                        <th scope="col">导入</th>
                        <th scope="col">IP</th>
                        <th scope="col">端口</th>
                        <th scope="col">产品</th>
                        <th scope="col">组织</th>
                        <th scope="col">主机名</th>
                        <th scope="col">地区</th>
                        <th scope="col">标题</th>
                        <th scope="col">Harbor</th>
                        <th scope="col">操作</th>
                      </tr>
                    </thead>
                    <tbody>
                      {items.map((item) => (
                        <tr key={keyOf(item)}>
                          <td>
                            {item.harbor ? (
                              <input
                                type="checkbox"
                                checked={Boolean(checked[keyOf(item)])}
                                onChange={() => toggle(item)}
                                aria-label={`导入 ${item.ip}:${item.port}`}
                              />
                            ) : (
                              <span className="flag-no">—</span>
                            )}
                          </td>
                          <td>{item.ip}</td>
                          <td>{item.port}</td>
                          <td>{item.product || "—"}</td>
                          <td className="clip" title={item.org || ""}>{item.org || "—"}</td>
                          <td className="clip" title={(item.hostnames || []).join("、")}>{(item.hostnames || []).join("、") || "—"}</td>
                          <td>{[item.country, item.city].filter(Boolean).join(" ") || "—"}</td>
                          <td className="clip" title={item.title || ""}>{item.title || "—"}</td>
                          <td><span className={item.harbor ? "flag-yes" : "flag-no"}>{item.harbor ? "是" : "否"}</span></td>
                          <td>
                            <div className="row-actions">
                              <button type="button" className="op-btn" onClick={() => openDetail(item)}>详情</button>
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : null}
              <div className="pager">
                <span>{range}</span>
                <div className="pager-actions">
                  {harborCount > 0 ? (
                    <button type="button" className="ghost" onClick={selectHarbor} disabled={busy}>全选 Harbor</button>
                  ) : null}
                  <Link href="/assets">查看资产</Link>
                  {uiPages > 1 ? (
                    <>
                      <button type="button" className="ghost" disabled={busy || !canPrev} onClick={() => run(applied, rowPage - 1, false)}>上一页</button>
                      <span>{rowPage} / {uiPages}</span>
                      <button type="button" className="ghost" disabled={busy || !canNext} onClick={() => run(applied, rowPage + 1, false)}>下一页</button>
                    </>
                  ) : null}
                </div>
              </div>
            </section>
          ) : null}
        </div>
      ) : (
        <>
          <PageHeader
            title="Shodan 测绘"
            lead="检索、统计、趋势和实时流使用已保存的 Shodan 密钥。查询不限定产品。服务被识别为 Harbor 时，可以导入到资产库。"
          />
          <ModeTabs mode={mode} setMode={setMode} />
          {mode === "count" ? <CountPanel query={query} setQuery={setQuery} busy={busy} setBusy={setBusy} note={note} /> : null}
          {mode === "trends" ? <TrendPanel query={query} setQuery={setQuery} busy={busy} setBusy={setBusy} note={note} /> : null}
          {mode === "stream" ? <StreamPanel busy={busy} setBusy={setBusy} note={note} onDetail={openDetail} /> : null}
        </>
      )}
      {detail ? (
        <div className="modal-backdrop" onClick={() => setDetail(null)}>
          <div className="modal detail-modal" role="dialog" aria-modal="true" aria-labelledby="shodan-detail-title" onClick={(event) => event.stopPropagation()}>
            <div className="modal-head">
              <h2 id="shodan-detail-title">主机详情</h2>
              <button type="button" className="ghost" onClick={() => setDetail(null)}>关闭</button>
            </div>
            <dl className="meta">
              <dt>IP</dt><dd>{detail.ip}</dd>
              <dt>组织</dt><dd>{detail.org || "—"}</dd>
              <dt>地区</dt><dd>{[detail.country, detail.city].filter(Boolean).join(" ") || "—"}</dd>
              <dt>主机名</dt><dd>{(detail.hostnames || []).join("、") || "—"}</dd>
            </dl>
            <div className="repo-table-wrap">
              <table className="repo-table">
                <thead>
                  <tr>
                    <th scope="col">端口</th>
                    <th scope="col">产品</th>
                    <th scope="col">Harbor</th>
                    <th scope="col">标题</th>
                    <th scope="col">摘要</th>
                  </tr>
                </thead>
                <tbody>
                  {(detail.ports || []).map((port) => (
                    <tr key={port.port}>
                      <td>{port.port}</td>
                      <td>{port.product || "—"}</td>
                      <td><span className={port.harbor ? "flag-yes" : "flag-no"}>{port.harbor ? "是" : "否"}</span></td>
                      <td>{port.title || "—"}</td>
                      <td className="clip" title={port.banner || ""}>{port.banner || "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      ) : null}
    </>
  );
}

function ModeTabs({ mode, setMode }) {
  return (
    <div className="segment" role="tablist" aria-label="Shodan 能力">
      {MODES.map(([id, label]) => (
        <button key={id} type="button" role="tab" aria-selected={mode === id} onClick={() => setMode(id)}>{label}</button>
      ))}
    </div>
  );
}

function SearchForm({ query, setQuery, busy, onSearch, onReset, showReset }) {
  return (
    <form className="shodan-search" onSubmit={onSearch}>
      <input
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        placeholder='例如 product:"Harbor" 或 port:443'
        aria-label="Shodan 查询"
      />
      <button type="submit" disabled={busy}>搜索</button>
      {showReset ? <button type="button" className="ghost" onClick={onReset}>重置</button> : null}
    </form>
  );
}

function batchForRow(rowPage) {
  return Math.floor(((rowPage - 1) * ROW_PAGE) / BATCH) + 1;
}

function formatNum(value) {
  return Number(value || 0).toLocaleString("zh-CN");
}

function keyOf(item) {
  return `${item.ip}:${item.port}`;
}
