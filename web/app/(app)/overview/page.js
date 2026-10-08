"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { api } from "../../../lib/api";
import { allows, useAccess } from "../../../lib/access";
import PageHeader from "../../../components/page-header";

export default function OverviewPage() {
  const { permissions } = useAccess();
  const [items, setItems] = useState([]);
  const [stats, setStats] = useState({ total: 0, public_count: 0, private_count: 0, companies: 0 });
  const [banner, setBanner] = useState("");

  useEffect(() => {
    api("/api/assets?limit=8")
      .then((data) => {
        setItems(data.items || []);
        setStats(data);
      })
      .catch((err) => setBanner(err.message));
  }, []);

  return (
    <>
      <PageHeader title="总览" lead="已保存仓库的数量、公开情况和关联公司。" />
      {banner ? <p className="banner bad" role="alert">{banner}</p> : null}
      <section className="stats" aria-label="资产统计">
        <article className="stat"><span>仓库</span><strong>{stats.total || 0}</strong></article>
        <article className="stat"><span>公开项目</span><strong>{stats.public_count || 0}</strong></article>
        <article className="stat"><span>私有开发</span><strong>{stats.private_count || 0}</strong></article>
        <article className="stat"><span>关联公司</span><strong>{stats.companies || 0}</strong></article>
      </section>
      <div className="quick">
        {allows(permissions, "collect") ? <Link href="/collect">去采集</Link> : null}
        {allows(permissions, "shodan") ? <Link href="/shodan">Shodan 测绘</Link> : null}
        {allows(permissions, "fofa") ? <Link href="/fofa">FOFA 测绘</Link> : null}
        {allows(permissions, "assets") ? <Link href="/assets">查看资产</Link> : null}
        {allows(permissions, "import") ? <Link href="/assets?import=csv">导入资产</Link> : null}
        {allows(permissions, "apikey") ? <Link href="/settings">配置密钥</Link> : null}
      </div>
      <section className="panel">
        <h2>最近保存</h2>
        {items.length === 0 ? (
          <p className="empty">还没有保存的仓库。</p>
        ) : (
          <div className="asset-list">
            {items.map((item) => (
              <article key={item.id} className="asset-row compact">
                <span>
                  <i>仓库名称</i>
                  {allows(permissions, "assets") ? <Link href={`/assets/${item.id}`}>{item.repo_name}</Link> : item.repo_name}
                </span>
                <span><i>Harbor URL</i>{item.harbor_url}</span>
                <span><i>关联公司</i>{item.company || "—"}</span>
                <span><i>仓库大小</i>{item.size_magnitude} {item.size_unit}</span>
              </article>
            ))}
          </div>
        )}
      </section>
    </>
  );
}
