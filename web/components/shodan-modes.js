"use client";

import { useState } from "react";
import { api } from "../lib/api";
import { downloadPost } from "../lib/blob";

const FACET_LABEL = {
  country: "国家",
  org: "组织",
  as_organization: "组织",
  port: "端口",
  protocol: "协议",
  os: "系统",
  city: "城市",
  asn: "ASN",
  server: "服务",
};

export function CountPanel({ query, setQuery, busy, setBusy, note }) {
  const [page, setPage] = useState(null);

  async function onSubmit(event) {
    event.preventDefault();
    setBusy(true);
    try {
      const data = await api("/api/shodan/count", {
        method: "POST",
        body: JSON.stringify({ query: query.trim(), facets: "country:8,org:8,port:8" }),
      });
      setPage(data);
      note(`匹配 ${formatNum(data.total)} 条`, !data.total);
    } catch (err) {
      setPage(null);
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel table-panel">
      <form className="table-toolbar" onSubmit={onSubmit}>
        <div className="search-row">
          <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder='例如 product:"Harbor"' aria-label="统计查询" />
          <button type="submit" disabled={busy}>统计</button>
        </div>
      </form>
      <p className="hint">统计使用 Shodan 的 /shodan/host/count，返回总数和国家、组织、端口分面，不拉取主机列表。</p>
      {page ? (
        <>
          <div className="mini-stats">
            <span>总数 <b>{formatNum(page.total)}</b></span>
            <span>查询 <b>{page.query}</b></span>
          </div>
          <FacetGrid facets={page.facets} />
        </>
      ) : null}
    </section>
  );
}

export function TrendPanel({ query, setQuery, busy, setBusy, note }) {
  const [page, setPage] = useState(null);

  async function onSubmit(event) {
    event.preventDefault();
    setBusy(true);
    try {
      const data = await api("/api/shodan/trends", {
        method: "POST",
        body: JSON.stringify({ query: query.trim(), facets: "country:8" }),
      });
      setPage(data);
      note(`最近 ${data.months?.length || 0} 个月`, (data.months || []).length === 0);
    } catch (err) {
      setPage(null);
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  const max = Math.max(1, ...((page?.months || []).map((item) => item.count || 0)));

  return (
    <section className="panel table-panel">
      <form className="table-toolbar" onSubmit={onSubmit}>
        <div className="search-row">
          <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder='例如 product:"Harbor"' aria-label="趋势查询" />
          <button type="submit" disabled={busy}>查询趋势</button>
        </div>
      </form>
      <p className="hint">趋势使用 trends.shodan.io 的历史检索，按月给出数量，并附上最近一个月的国家分布。</p>
      {page ? (
        <>
          <div className="mini-stats">
            <span>累计 <b>{formatNum(page.total)}</b></span>
          </div>
          <div className="bars" aria-label="月度数量">
            {(page.months || []).map((item) => (
              <div className="bar-row" key={item.month}>
                <span>{item.month}</span>
                <span className="bar-track"><span className="bar-fill" style={{ width: `${Math.max(2, Math.round((item.count / max) * 100))}%` }} /></span>
                <span>{formatNum(item.count)}</span>
              </div>
            ))}
          </div>
          <FacetGrid facets={page.facets} />
        </>
      ) : null}
    </section>
  );
}

export function StreamPanel({ busy, setBusy, note, onDetail }) {
  const [kind, setKind] = useState("custom");
  const [query, setQuery] = useState('product:"Harbor"');
  const [ports, setPorts] = useState("80,443");
  const [countries, setCountries] = useState("CN");
  const [limit, setLimit] = useState("20");
  const [items, setItems] = useState([]);
  const [checked, setChecked] = useState({});

  const selected = items.filter((item) => item.harbor && checked[keyOf(item)]);

  async function onSubmit(event) {
    event.preventDefault();
    setBusy(true);
    try {
      const data = await api("/api/shodan/stream", {
        method: "POST",
        body: JSON.stringify({
          kind,
          query: query.trim(),
          ports: ports.trim(),
          countries: countries.trim(),
          limit: Number(limit) || 20,
        }),
      });
      const next = data.items || [];
      setItems(next);
      setChecked({});
      const harbor = next.filter((item) => item.harbor).length;
      note(next.length ? `已接收 ${next.length} 条，其中 Harbor ${harbor} 条` : "这段时间没有匹配的横幅", next.length === 0);
    } catch (err) {
      setItems([]);
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function exportPage() {
    setBusy(true);
    try {
      await downloadPost("/api/shodan/export", { items }, "shodan-stream.csv");
      note("已导出本次实时流", false);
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
      const data = await api("/api/shodan/import", {
        method: "POST",
        body: JSON.stringify({ items: selected.map((item) => ({ ip: item.ip, port: item.port })) }),
      });
      note(`已导入 ${data.items?.length || 0} 个仓库`, false);
      setChecked({});
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel table-panel">
      <form className="table-toolbar" onSubmit={onSubmit}>
        <div className="search-row">
          <select aria-label="实时流类型" value={kind} onChange={(event) => setKind(event.target.value)}>
            <option value="custom">自定义查询</option>
            <option value="ports">端口</option>
            <option value="countries">国家</option>
            <option value="alert">告警</option>
          </select>
          {kind === "custom" ? (
            <input value={query} onChange={(event) => setQuery(event.target.value)} aria-label="实时查询" placeholder='product:"Harbor"' />
          ) : null}
          {kind === "ports" ? (
            <input value={ports} onChange={(event) => setPorts(event.target.value)} aria-label="端口列表" placeholder="80,443" />
          ) : null}
          {kind === "countries" ? (
            <input value={countries} onChange={(event) => setCountries(event.target.value)} aria-label="国家代码" placeholder="CN" />
          ) : null}
          <input className="limit" value={limit} onChange={(event) => setLimit(event.target.value)} aria-label="条数" inputMode="numeric" />
          <button type="submit" disabled={busy}>拉取</button>
        </div>
        <div className="toolbar-actions">
          <button type="button" className="ghost" onClick={exportPage} disabled={busy || items.length === 0}>导出</button>
          <button type="button" onClick={importHarbor} disabled={busy || selected.length === 0}>导入 Harbor</button>
        </div>
      </form>
      <p className="hint">实时流连接 stream.shodan.io。自定义查询、端口、国家和告警分别对应 custom、ports、countries 和 alert。达到条数上限或约 18 秒后停止。只有识别为 Harbor 的结果可以导入。</p>
      {items.length > 0 ? (
        <ObserveTable
          items={items}
          checked={checked}
          onToggle={(item) => {
            const key = keyOf(item);
            setChecked((current) => ({ ...current, [key]: !current[key] }));
          }}
          onDetail={onDetail}
          showTime
        />
      ) : null}
    </section>
  );
}

export function ObserveTable({ items, checked, onToggle, onDetail, showTime }) {
  return (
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
            {showTime ? <th scope="col">时间</th> : null}
            <th scope="col">Harbor</th>
            <th scope="col">操作</th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => (
            <tr key={keyOf(item)}>
              <td>
                {item.harbor ? (
                  <input type="checkbox" checked={Boolean(checked[keyOf(item)])} onChange={() => onToggle(item)} aria-label={`导入 ${item.ip}:${item.port}`} />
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
              {showTime ? <td>{item.timestamp || "—"}</td> : null}
              <td><span className={item.harbor ? "flag-yes" : "flag-no"}>{item.harbor ? "是" : "否"}</span></td>
              <td>
                <div className="row-actions">
                  <button type="button" className="op-btn" onClick={() => onDetail(item)}>详情</button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function FacetGrid({ facets }) {
  if (!facets || facets.length === 0) return <p className="empty">没有分面数据</p>;
  return (
    <div className="facet-grid">
      {facets.map((group) => (
        <section className="facet-card" key={`${group.name}-${group.month || ""}`}>
          <h3>{facetTitle(group)}</h3>
          <ul>
            {group.values.map((item) => (
              <li key={item.value}>
                <span>{item.value}</span>
                <b>{formatNum(item.count)}</b>
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

function facetTitle(group) {
  const name = FACET_LABEL[group.name] || group.name;
  return group.month ? `${name} · ${group.month}` : name;
}

function formatNum(value) {
  return Number(value || 0).toLocaleString("zh-CN");
}

function keyOf(item) {
  return `${item.ip}:${item.port}`;
}
