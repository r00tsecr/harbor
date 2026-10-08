"use client";

import { useEffect } from "react";

export default function PageHeader({ title, lead }) {
  useEffect(() => {
    document.title = `${title} · Harbor 资产测绘`;
  }, [title]);
  return (
    <header className="page-head">
      <h1>{title}</h1>
      {lead ? <p className="lead">{lead}</p> : null}
    </header>
  );
}
