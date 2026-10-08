"use client";

import { useEffect } from "react";
import VendorPage from "./vendor-page";
import CsvImport from "./csv-import";

const TABS = [
  { id: "csv", label: "CSV" },
  { id: "shodan", label: "Shodan" },
  { id: "fofa", label: "FOFA" },
  { id: "hunter", label: "Hunter" },
];

export default function ImportDialog({ tab, onTab, onClose, onImported }) {
  useEffect(() => {
    function onKey(event) {
      if (event.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="import-title"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="modal-head">
          <h2 id="import-title">导入</h2>
          <button type="button" className="ghost" onClick={onClose}>关闭</button>
        </div>
        <div className="tabs" role="tablist" aria-label="导入方式">
          {TABS.map((item) => (
            <button
              key={item.id}
              type="button"
              className="tab"
              role="tab"
              aria-selected={tab === item.id}
              onClick={() => onTab(item.id)}
            >
              {item.label}
            </button>
          ))}
        </div>
        {tab === "csv" ? (
          <section>
            <h2>CSV 导入</h2>
            <p className="lead">下载模板，填好仓库记录后上传。表头或单位不符合时不会写入。</p>
            <CsvImport onImported={onImported} />
          </section>
        ) : null}
        {tab === "shodan" ? (
          <VendorPage
            embedded
            source="shodan"
            title="Shodan"
            lead="预览 Shodan 中的 Harbor，勾选后导入到资产库。"
            placeholder='product:"Harbor"'
            hint='留空时使用 product:"Harbor"。检索中国大陆可填写 country:"CN" product:"Harbor"。'
            onImported={onImported}
          />
        ) : null}
        {tab === "fofa" ? (
          <VendorPage
            embedded
            source="fofa"
            title="FOFA"
            lead="预览 FOFA 中的 Harbor，勾选后导入到资产库。"
            placeholder='app="Harbor"'
            hint='留空时使用 app="Harbor"。FOFA 需要 email 和 apikey。'
            email
            onImported={onImported}
          />
        ) : null}
        {tab === "hunter" ? (
          <VendorPage
            embedded
            source="hunter"
            title="Hunter"
            lead="预览 Hunter 中的 Harbor，勾选后导入到资产库。"
            placeholder='app.name="Harbor"'
            hint='留空时使用 app.name="Harbor"。'
            onImported={onImported}
          />
        ) : null}
      </div>
    </div>
  );
}
