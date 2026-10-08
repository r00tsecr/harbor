"use client";

import { useEffect, useState } from "react";
import { api } from "../lib/api";
import { useAccess } from "../lib/access";

export default function AccessAdmin() {
  const { username: currentUser } = useAccess();
  const [users, setUsers] = useState([]);
  const [roles, setRoles] = useState([]);
  const [catalog, setCatalog] = useState([]);
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);
  const [userForm, setUserForm] = useState(null);
  const [roleForm, setRoleForm] = useState(null);

  async function load() {
    const [userData, roleData] = await Promise.all([api("/api/users"), api("/api/roles")]);
    setUsers(userData.users || []);
    setRoles(roleData.roles || []);
    setCatalog(roleData.permissions || []);
  }

  useEffect(() => {
    let stop = false;
    load().catch((err) => {
      if (!stop) note(err.message, true);
    });
    return () => {
      stop = true;
    };
  }, []);

  function note(message, isBad) {
    setBanner(message || "");
    setBad(Boolean(isBad));
  }

  function openUser(item) {
    setRoleForm(null);
    setUserForm(item ? {
      id: item.id,
      username: item.username,
      password: "",
      roleIds: (item.roles || []).map((role) => role.id),
      bootstrap: item.bootstrap,
      creating: false,
    } : {
      id: 0,
      username: "",
      password: "",
      roleIds: [],
      bootstrap: false,
      creating: true,
    });
  }

  function openRole(item) {
    setUserForm(null);
    setRoleForm(item ? {
      id: item.id,
      name: item.name,
      permissions: item.permissions || [],
      creating: false,
    } : {
      id: 0,
      name: "",
      permissions: [],
      creating: true,
    });
  }

  async function saveUser() {
    const username = userForm.username.trim();
    if (!username) {
      note("请填写用户名", true);
      return;
    }
    if (userForm.roleIds.length === 0) {
      note("请至少选择一个角色", true);
      return;
    }
    if (userForm.creating && userForm.password.length < 8) {
      note("密码至少 8 位", true);
      return;
    }
    if (!userForm.creating && userForm.password && userForm.password.length < 8) {
      note("密码至少 8 位", true);
      return;
    }
    const body = { username, role_ids: userForm.roleIds };
    if (userForm.creating || userForm.password) body.password = userForm.password;
    setBusy(true);
    try {
      await api(userForm.creating ? "/api/users" : `/api/users/${userForm.id}`, {
        method: userForm.creating ? "POST" : "PATCH",
        body: JSON.stringify(body),
      });
      setUserForm(null);
      await load();
      note(userForm.creating ? "已添加用户" : "已保存用户", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function removeUser(item) {
    if (!window.confirm(`删除用户 ${item.username}？`)) return;
    setBusy(true);
    try {
      await api(`/api/users/${item.id}`, { method: "DELETE" });
      await load();
      note("已删除用户", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function saveRole() {
    const name = roleForm.name.trim();
    if (!name) {
      note("请填写角色名", true);
      return;
    }
    setBusy(true);
    try {
      await api(roleForm.creating ? "/api/roles" : `/api/roles/${roleForm.id}`, {
        method: roleForm.creating ? "POST" : "PATCH",
        body: JSON.stringify({ name, permissions: roleForm.permissions }),
      });
      setRoleForm(null);
      await load();
      note(roleForm.creating ? "已添加角色" : "已保存角色", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function removeRole(item) {
    if (!window.confirm(`删除角色 ${item.name}？已分配该角色的用户会失去这些权限。`)) return;
    setBusy(true);
    try {
      await api(`/api/roles/${item.id}`, { method: "DELETE" });
      await load();
      note("已删除角色", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  const adminRole = roles.find((role) => role.builtin && role.name === "管理员");

  return (
    <div className="access-stack">
      <p className="hint">用户通过角色获得权限。内置角色「管理员」拥有全部权限，「只读」可以查看总览、资产、制品库、同步记录和同步日志。自定义角色勾选工作台页面和操作。重新登录后，侧栏按角色显示可以打开的页面。</p>
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      <section className="panel">
        <div className="panel-head">
          <h2>用户</h2>
          <button type="button" onClick={() => openUser(null)}>添加用户</button>
        </div>
        {users.length === 0 ? <p className="empty">还没有用户</p> : (
          <div className="repo-table-wrap">
            <table className="repo-table">
              <thead>
                <tr>
                  <th scope="col">用户名</th>
                  <th scope="col">角色</th>
                  <th scope="col">操作</th>
                </tr>
              </thead>
              <tbody>
                {users.map((item) => (
                  <tr key={item.id}>
                    <td>
                      <span className="name-line">
                        {item.username}
                        {item.bootstrap ? <span className="pill">初始账号</span> : null}
                      </span>
                    </td>
                    <td>{(item.roles || []).map((role) => role.name).join("、") || "—"}</td>
                    <td>
                      <div className="row-actions">
                        <button type="button" className="op-btn" onClick={() => openUser(item)} disabled={busy}>编辑</button>
                        {item.bootstrap || item.username === currentUser ? null : (
                          <button type="button" className="op-btn" onClick={() => removeUser(item)} disabled={busy}>删除</button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      <section className="panel">
        <div className="panel-head">
          <h2>角色</h2>
          <button type="button" onClick={() => openRole(null)}>添加角色</button>
        </div>
        {roles.length === 0 ? <p className="empty">还没有角色</p> : (
          <div className="repo-table-wrap">
            <table className="repo-table">
              <thead>
                <tr>
                  <th scope="col">角色</th>
                  <th scope="col">权限</th>
                  <th scope="col">操作</th>
                </tr>
              </thead>
              <tbody>
                {roles.map((item) => (
                  <tr key={item.id}>
                    <td>
                      <span className="name-line">
                        {item.name}
                        {item.builtin ? <span className="pill">内置</span> : null}
                      </span>
                    </td>
                    <td>{permText(item.permissions || [], catalog)}</td>
                    <td>
                      {item.builtin ? <span className="flag-no">—</span> : (
                        <div className="row-actions">
                          <button type="button" className="op-btn" onClick={() => openRole(item)} disabled={busy}>编辑</button>
                          <button type="button" className="op-btn" onClick={() => removeRole(item)} disabled={busy}>删除</button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {userForm ? (
        <UserDialog
          form={userForm}
          roles={roles}
          adminRole={adminRole}
          users={users}
          busy={busy}
          onChange={setUserForm}
          onClose={() => setUserForm(null)}
          onSave={saveUser}
        />
      ) : null}
      {roleForm ? (
        <RoleDialog
          form={roleForm}
          catalog={catalog}
          busy={busy}
          onChange={setRoleForm}
          onClose={() => setRoleForm(null)}
          onSave={saveRole}
        />
      ) : null}
    </div>
  );
}

function permText(ids, catalog) {
  if (catalog.length > 0 && ids.length >= catalog.length) return "全部";
  const labels = catalog.filter((item) => ids.includes(item.id)).map((item) => item.label);
  return labels.join("、") || "—";
}

function UserDialog({ form, roles, adminRole, users, busy, onChange, onClose, onSave }) {
  useEffect(() => {
    function onKey(event) {
      if (event.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  function locked(role) {
    if (!adminRole || role.id !== adminRole.id) return false;
    if (form.bootstrap) return true;
    const holders = users.filter((item) => (item.roles || []).some((assigned) => assigned.id === role.id)).length;
    return holders <= 1 && form.roleIds.includes(role.id);
  }

  function toggle(role) {
    if (locked(role)) return;
    const has = form.roleIds.includes(role.id);
    onChange({
      ...form,
      roleIds: has ? form.roleIds.filter((id) => id !== role.id) : [...form.roleIds, role.id],
    });
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal detail-modal" role="dialog" aria-modal="true" aria-labelledby="user-form-title" onClick={(event) => event.stopPropagation()}>
        <div className="modal-head">
          <h2 id="user-form-title">{form.creating ? "添加用户" : "编辑用户"}</h2>
          <button type="button" className="ghost" onClick={onClose}>关闭</button>
        </div>
        <div className="form-stack">
          <label>
            用户名
            <input value={form.username} onChange={(event) => onChange({ ...form, username: event.target.value })} aria-label="用户名" autoComplete="off" />
          </label>
          <label>
            {form.creating ? "密码" : "新密码"}
            <input type="password" value={form.password} placeholder={form.creating ? "" : "留空则不修改"} onChange={(event) => onChange({ ...form, password: event.target.value })} aria-label={form.creating ? "密码" : "新密码"} autoComplete="new-password" />
          </label>
          <fieldset className="perm-group">
            <legend>角色</legend>
            <div className="role-picks">
              {roles.map((role) => (
                <label key={role.id}>
                  <input type="checkbox" checked={form.roleIds.includes(role.id)} disabled={locked(role)} onChange={() => toggle(role)} />
                  {role.name}
                </label>
              ))}
            </div>
          </fieldset>
          <div className="setting-actions">
            <button type="button" onClick={onSave} disabled={busy}>保存用户</button>
            <button type="button" className="ghost" onClick={onClose}>取消</button>
          </div>
        </div>
      </div>
    </div>
  );
}

function RoleDialog({ form, catalog, busy, onChange, onClose, onSave }) {
  useEffect(() => {
    function onKey(event) {
      if (event.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const groups = [];
  catalog.forEach((item) => {
    if (!groups.includes(item.group)) groups.push(item.group);
  });

  function toggle(id) {
    const has = form.permissions.includes(id);
    onChange({
      ...form,
      permissions: has ? form.permissions.filter((item) => item !== id) : [...form.permissions, id],
    });
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal" role="dialog" aria-modal="true" aria-labelledby="role-form-title" onClick={(event) => event.stopPropagation()}>
        <div className="modal-head">
          <h2 id="role-form-title">{form.creating ? "添加角色" : "编辑角色"}</h2>
          <button type="button" className="ghost" onClick={onClose}>关闭</button>
        </div>
        <div className="form-stack">
          <label>
            角色名
            <input value={form.name} onChange={(event) => onChange({ ...form, name: event.target.value })} aria-label="角色名" autoComplete="off" />
          </label>
          <div className="perm-groups">
            {groups.map((group) => (
              <fieldset key={group} className="perm-group">
                <legend>{group}</legend>
                {catalog.filter((item) => item.group === group).map((item) => (
                  <label key={item.id}>
                    <input type="checkbox" checked={form.permissions.includes(item.id)} onChange={() => toggle(item.id)} />
                    {item.label}
                  </label>
                ))}
              </fieldset>
            ))}
          </div>
          <div className="setting-actions">
            <button type="button" onClick={onSave} disabled={busy}>保存角色</button>
            <button type="button" className="ghost" onClick={onClose}>取消</button>
          </div>
        </div>
      </div>
    </div>
  );
}
