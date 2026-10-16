"use client";

import { useEffect, useState } from "react";
import { api } from "../../../lib/api";
import { allows, useAccess } from "../../../lib/access";
import PageHeader from "../../../components/page-header";
import AccessAdmin from "../../../components/access-admin";
import IPBans from "../../../components/ip-bans";

const EMPTY = {
  shodan_apikey: "",
  shodan_apikey_set: false,
  shodan_base: "",
  fofa_email: "",
  fofa_apikey: "",
  fofa_apikey_set: false,
  fofa_base: "",
  hunter_apikey: "",
  hunter_apikey_set: false,
  hunter_base: "",
};

export default function SettingsPage() {
  const { permissions } = useAccess();
  const manageKeys = allows(permissions, "apikey");
  const manageUsers = allows(permissions, "users");
  const [status, setStatus] = useState(EMPTY);
  const [shodan, setShodan] = useState("");
  const [shodanBase, setShodanBase] = useState("");
  const [email, setEmail] = useState("");
  const [fofa, setFofa] = useState("");
  const [fofaBase, setFofaBase] = useState("");
  const [hunter, setHunter] = useState("");
  const [hunterBase, setHunterBase] = useState("");
  const [checks, setChecks] = useState({});
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!manageKeys) return undefined;
    let stop = false;
    refresh()
      .then((data) => {
        if (stop || !data) return;
        if (data.shodan_apikey_set) loadQuota("shodan");
        if (data.fofa_apikey_set && data.fofa_email) loadQuota("fofa");
        if (data.hunter_apikey_set) loadQuota("hunter");
      })
      .catch((err) => {
        if (!stop) {
          setBanner(err.message);
          setBad(true);
        }
      });
    return () => {
      stop = true;
    };
  }, [manageKeys]);

  function apply(data) {
    const next = { ...EMPTY, ...data };
    setStatus(next);
    setShodan(next.shodan_apikey || "");
    setShodanBase(next.shodan_base || "");
    setEmail(next.fofa_email || "");
    setFofa(next.fofa_apikey || "");
    setFofaBase(next.fofa_base || "");
    setHunter(next.hunter_apikey || "");
    setHunterBase(next.hunter_base || "");
  }

  async function refresh() {
    const data = await api("/api/settings");
    apply(data);
    return data;
  }

  async function loadQuota(source) {
    try {
      const data = await api("/api/settings/check", { method: "POST", body: JSON.stringify({ source }) });
      setChecks((current) => ({ ...current, [source]: data.fields || [] }));
    } catch (err) {
      setChecks((current) => ({ ...current, [source]: [{ label: "配额", value: err.message }] }));
    }
  }

  function note(message, isBad) {
    setBanner(message || "");
    setBad(Boolean(isBad));
  }

  async function save(body, done) {
    setBusy(true);
    try {
      const data = await api("/api/settings", { method: "POST", body: JSON.stringify(body) });
      apply(data);
      note(done, false);
      if (body.shodan_apikey) loadQuota("shodan");
      if (body.fofa_apikey && body.fofa_email) loadQuota("fofa");
      if (body.hunter_apikey) loadQuota("hunter");
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  function saveShodan() {
    if (!shodan.trim()) {
      note("请填写 Shodan apikey", true);
      return;
    }
    save({ shodan_apikey: shodan.trim(), shodan_base: shodanBase.trim() }, "Shodan 已保存");
  }

  function saveFofa() {
    if (!email.trim() || !fofa.trim()) {
      note("请同时填写 FOFA email 和 apikey", true);
      return;
    }
    save({ fofa_email: email.trim(), fofa_apikey: fofa.trim(), fofa_base: fofaBase.trim() }, "FOFA 已保存");
  }

  function saveHunter() {
    if (!hunter.trim()) {
      note("请填写 Hunter apikey", true);
      return;
    }
    save({ hunter_apikey: hunter.trim(), hunter_base: hunterBase.trim() }, "Hunter 已保存");
  }

  async function check(source, body) {
    setBusy(true);
    try {
      const data = await api("/api/settings/check", { method: "POST", body: JSON.stringify({ source, ...body }) });
      setChecks((current) => ({ ...current, [source]: data.fields || [] }));
      note(`${labelOf(source)} 检查通过`, false);
    } catch (err) {
      setChecks((current) => ({ ...current, [source]: [] }));
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function clear(keys, source) {
    setBusy(true);
    try {
      const data = await api("/api/settings", {
        method: "POST",
        body: JSON.stringify({ clear: keys }),
      });
      apply(data);
      setChecks((current) => ({ ...current, [source]: [] }));
      note("已清除", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <PageHeader title="设置" lead={manageKeys ? "每个平台单独保存和检查。接口地址留空时使用官方源。已保存的 apikey 显示在对应输入框中，导入和测绘留空时使用这里的值。已配置的平台会显示账户里能读到的配额。" : "添加用户并分配角色。角色决定可以打开的工作台页面，以及下载、测绘、导入、删除制品、管理同步队列和配置 API Key。"} />
      {manageKeys && banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      {manageKeys ? <div className="setting-grid">
        <section className="setting" data-key="shodan">
          <div className="setting-top">
            <h2>Shodan</h2>
            <span className={status.shodan_apikey_set ? "pill on" : "pill"}>{status.shodan_apikey_set ? "已配置" : "未配置"}</span>
          </div>
          <label>
            apikey
            <input className="secret" type="text" value={shodan} onChange={(event) => setShodan(event.target.value)} autoComplete="off" spellCheck={false} aria-label="Shodan apikey" />
          </label>
          <label>
            接口地址
            <input type="url" value={shodanBase} placeholder="https://api.shodan.io" onChange={(event) => setShodanBase(event.target.value)} autoComplete="off" spellCheck={false} aria-label="Shodan 接口地址" />
          </label>
          <div className="setting-actions">
            <button type="button" onClick={saveShodan} disabled={busy}>保存</button>
            <button type="button" className="ghost" onClick={() => check("shodan", { shodan_apikey: shodan.trim() })} disabled={busy}>检查</button>
            {status.shodan_apikey_set || status.shodan_base ? (
              <button type="button" className="ghost" onClick={() => clear(["shodan_apikey", "shodan_base"], "shodan")} disabled={busy}>清除</button>
            ) : null}
          </div>
          <CheckList fields={checks.shodan} />
        </section>

        <section className="setting" data-key="fofa">
          <div className="setting-top">
            <h2>FOFA</h2>
            <span className={status.fofa_apikey_set && status.fofa_email ? "pill on" : "pill"}>{status.fofa_apikey_set && status.fofa_email ? "已配置" : "未配置"}</span>
          </div>
          <label>
            Email
            <input type="email" value={email} onChange={(event) => setEmail(event.target.value)} autoComplete="off" aria-label="FOFA email" />
          </label>
          <label>
            apikey
            <input className="secret" type="text" value={fofa} onChange={(event) => setFofa(event.target.value)} autoComplete="off" spellCheck={false} aria-label="FOFA apikey" />
          </label>
          <label>
            接口地址
            <input type="url" value={fofaBase} placeholder="https://fofa.info" onChange={(event) => setFofaBase(event.target.value)} autoComplete="off" spellCheck={false} aria-label="FOFA 接口地址" />
          </label>
          <div className="setting-actions">
            <button type="button" onClick={saveFofa} disabled={busy}>保存</button>
            <button type="button" className="ghost" onClick={() => check("fofa", { fofa_email: email.trim(), fofa_apikey: fofa.trim() })} disabled={busy}>检查</button>
            {status.fofa_apikey_set || status.fofa_email || status.fofa_base ? (
              <button type="button" className="ghost" onClick={() => clear(["fofa_email", "fofa_apikey", "fofa_base"], "fofa")} disabled={busy}>清除</button>
            ) : null}
          </div>
          <CheckList fields={checks.fofa} />
        </section>

        <section className="setting" data-key="hunter">
          <div className="setting-top">
            <h2>Hunter</h2>
            <span className={status.hunter_apikey_set ? "pill on" : "pill"}>{status.hunter_apikey_set ? "已配置" : "未配置"}</span>
          </div>
          <label>
            apikey
            <input className="secret" type="text" value={hunter} onChange={(event) => setHunter(event.target.value)} autoComplete="off" spellCheck={false} aria-label="Hunter apikey" />
          </label>
          <label>
            接口地址
            <input type="url" value={hunterBase} placeholder="https://hunter.qianxin.com" onChange={(event) => setHunterBase(event.target.value)} autoComplete="off" spellCheck={false} aria-label="Hunter 接口地址" />
          </label>
          <div className="setting-actions">
            <button type="button" onClick={saveHunter} disabled={busy}>保存</button>
            <button type="button" className="ghost" onClick={() => check("hunter", { hunter_apikey: hunter.trim() })} disabled={busy}>检查</button>
            {status.hunter_apikey_set || status.hunter_base ? (
              <button type="button" className="ghost" onClick={() => clear(["hunter_apikey", "hunter_base"], "hunter")} disabled={busy}>清除</button>
            ) : null}
          </div>
          <CheckList fields={checks.hunter} />
        </section>
      </div> : null}
      {manageUsers ? <AccessAdmin /> : null}
      {manageUsers ? <IPBans /> : null}
    </>
  );
}

function labelOf(source) {
  if (source === "fofa") return "FOFA";
  if (source === "hunter") return "Hunter";
  return "Shodan";
}

function CheckList({ fields }) {
  if (!fields || fields.length === 0) return null;
  return (
    <dl className="meta check-result">
      {fields.map((field) => (
        <FragmentRow key={field.label} label={field.label} value={field.value} />
      ))}
    </dl>
  );
}

function FragmentRow({ label, value }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>{value || "—"}</dd>
    </>
  );
}
