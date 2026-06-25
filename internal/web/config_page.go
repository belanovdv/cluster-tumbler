package web

import "net/http"

func ConfigHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(configPageHTML))
	}
}

const configPageHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>PT Cluster Tumblers - Configuration</title>
<link rel="icon" type="image/svg+xml" href="/assets/tumbler_logo_64.svg"/>

<style>
:root {
  --line:#e1e5ee;
  --muted:#66708a;
  --text:#20242c;
  --bg:#ffffff;
  --soft:#f7f8fb;
  --selected:#eef1f7;
}

* { box-sizing:border-box; }

body {
  margin:0;
  font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Arial,sans-serif;
  background:var(--bg);
  color:var(--text);
  font-size:15px;
}

.layout {
  display:grid;
  grid-template-columns:56px 1fr;
  min-height:100vh;
}

.rail {
  border-right:1px solid var(--line);
  display:flex;
  flex-direction:column;
  align-items:center;
  padding:18px 0;
  gap:18px;
}

.logo {
  width:38px;
  height:38px;
  display:grid;
  place-items:center;
}

.logo img { width:38px; height:38px; display:block; }

.nav-icon {
  width:40px;
  height:40px;
  border-radius:10px;
  display:grid;
  place-items:center;
  text-decoration:none;
}

.nav-icon.active { background:var(--selected); }

.main {
  padding:30px;
  overflow:hidden;
}

.title {
  font-size:26px;
  font-weight:700;
  margin-bottom:20px;
}

.content {
  display:grid;
  grid-template-columns:240px 1fr;
  gap:20px;
  height:calc(100vh - 96px);
}

.panel {
  border:1px solid var(--line);
  border-radius:14px;
  background:#fff;
  overflow:hidden;
  min-height:0;
  display:flex;
  flex-direction:column;
}

.panel-header {
  padding:14px 16px;
  font-weight:700;
  flex:0 0 auto;
  background:#363949;
  color:#fff;
}

.panel-body {
  flex:1 1 auto;
  overflow-y:auto;
  min-height:0;
}

/* ── left nav ─────────────────────────────────── */

.nav-section {
  padding:10px 14px 4px;
  font-size:11px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.06em;
  color:var(--muted);
  border-top:1px solid var(--line);
  margin-top:4px;
}

.nav-section:first-child {
  border-top:none;
  margin-top:0;
}

.nav-item {
  padding:7px 14px 7px 22px;
  font-size:13px;
  cursor:pointer;
  border-bottom:1px solid #f0f2f6;
  white-space:nowrap;
  overflow:hidden;
  text-overflow:ellipsis;
}

.nav-item.top {
  padding-left:14px;
  font-weight:500;
}

.nav-item:last-child { border-bottom:none; }
.nav-item:hover { background:#f5f7fb; }
.nav-item.active { background:var(--selected); font-weight:600; }

/* ── right settings ───────────────────────────── */

.settings-path {
  position:sticky;
  top:0;
  padding:7px 16px;
  font-size:12px;
  font-weight:700;
  font-family:ui-monospace,"Cascadia Code","Fira Code",monospace;
  color:var(--muted);
  background:var(--soft);
  border-bottom:1px solid var(--line);
  z-index:1;
}

.cfg-kv {
  display:grid;
  grid-template-columns:280px 1fr;
  gap:12px;
  padding:7px 16px;
  border-bottom:1px solid #f0f2f6;
  font-size:13px;
}

.cfg-kv:last-child { border-bottom:none; }
.cfg-kv.sub { padding-left:32px; }

.cfg-key {
  font-family:ui-monospace,"Cascadia Code","Fira Code",monospace;
  color:var(--muted);
  overflow:hidden;
  text-overflow:ellipsis;
  white-space:nowrap;
}

.cfg-val {
  font-family:ui-monospace,"Cascadia Code","Fira Code",monospace;
  color:var(--text);
  word-break:break-all;
}

.cfg-subsection {
  padding:5px 16px 5px 32px;
  font-size:11px;
  font-weight:700;
  letter-spacing:.03em;
  color:var(--muted);
  background:#f0f2f7;
  border-bottom:1px solid var(--line);
}

.empty {
  color:var(--muted);
  padding:18px;
}
</style>
</head>

<body>
<div class="layout">
  <aside class="rail">
    <div class="logo" title="PT">
      <img src="assets/brand-icon.svg" alt="PT"/>
    </div>

    <a class="nav-icon" href="/" title="View" data-minrole="viewer">
      <img src="assets/node-tree_16.svg" alt="View" width="16" height="16"/>
    </a>
    <a class="nav-icon active" href="/config" title="Config" data-minrole="operator">
      <img src="assets/config_24.svg" alt="Config" width="24" height="24"/>
    </a>
    <a class="nav-icon" href="/users" title="Users" data-minrole="administrator">
      <img src="assets/user-badge-gear_24.svg" alt="Users" width="24" height="24"/>
    </a>
  </aside>

  <main class="main">
    <div class="title">PT Cluster Tumblers</div>

    <div class="content">
      <section class="panel">
        <div class="panel-header">Configuration</div>
        <div class="panel-body" id="cfg-nav">
          <div class="empty">Loading…</div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-header">Settings</div>
        <div class="panel-body" id="cfg-settings">
          <div class="empty">Select a section</div>
        </div>
      </section>
    </div>
  </main>
</div>

<script>
let cfg = null;
let selected = null; // e.g. 'etcd', 'cluster', 'nodes/node1', 'roles/core'

function escapeHtml(s) {
  return String(s)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

function fmtVal(v) {
  if (Array.isArray(v)) {
    return '[' + v.map(x => escapeHtml(String(x))).join(', ') + ']';
  }
  if (v === null || v === undefined) return '-';
  return escapeHtml(String(v));
}

function kv(key, val, sub) {
  return '<div class="cfg-kv' + (sub ? ' sub' : '') + '">' +
    '<span class="cfg-key">' + escapeHtml(key) + '</span>' +
    '<span class="cfg-val">' + fmtVal(val) + '</span>' +
    '</div>';
}

function pathLabel(p) {
  return '<div class="settings-path">' + escapeHtml(p) + '</div>';
}

function subsection(label) {
  return '<div class="cfg-subsection">' + escapeHtml(label) + '</div>';
}

// ── section renderers ──────────────────────────────────────

function settingsEtcd() {
  let h = pathLabel('etcd');
  for (const [k, v] of Object.entries(cfg.etcd || {})) {
    h += kv('etcd.' + k, v);
  }
  return h;
}

function settingsCluster() {
  let h = pathLabel('cluster');
  for (const [k, v] of Object.entries(cfg.cluster || {})) {
    h += kv('cluster.' + k, v);
  }
  return h;
}

function settingsClusterGroup(id) {
  const g = (cfg.cluster_groups || {})[id] || {};
  let h = pathLabel('cluster_groups/' + id);
  if (g.name !== undefined) h += kv('cluster_group.name', g.name);
  return h;
}

function settingsNode(id) {
  const n = (cfg.nodes || {})[id] || {};
  let h = pathLabel('nodes/' + id);
  if (n.name     !== undefined) h += kv('node.name',     n.name);
  if (n.hostname !== undefined) h += kv('node.hostname', n.hostname);
  if (n.ipv4     !== undefined) h += kv('node.ipv4',     n.ipv4);
  if (n.management_groups && n.management_groups.length > 0)
    h += kv('node.management_groups', n.management_groups);
  if (n.roles && n.roles.length > 0)
    h += kv('node.roles', n.roles);
  return h;
}

function settingsMG(id) {
  const mg = (cfg.management_groups || {})[id] || {};
  let h = pathLabel('management_groups/' + id);
  if (mg.name          !== undefined) h += kv('mg.name',          mg.name);
  if (mg.cluster_group !== undefined) h += kv('mg.cluster_group', mg.cluster_group);
  if (mg.mode          !== undefined) h += kv('mg.mode',          mg.mode);
  if (mg.priority      !== undefined) h += kv('mg.priority',      mg.priority);
  const mgRoles = mg.defaults?.roles;
  if (mgRoles) {
    for (const [role, rs] of Object.entries(mgRoles)) {
      h += kv('mg.defaults.roles.' + role + '.mode', rs.mode);
    }
  }
  return h;
}

function settingsRole(id) {
  const r = (cfg.roles || {})[id] || {};
  let h = pathLabel('roles/' + id);
  if (r.name) h += kv('role.name', r.name);
  if (r.actors) {
    for (const [actor, cmd] of Object.entries(r.actors)) {
      h += kv('role.actors.' + actor, cmd);
    }
  }
  if (r.timeouts) {
    for (const [k, v] of Object.entries(r.timeouts)) {
      h += kv('role.timeouts.' + k, v);
    }
  }
  return h;
}

// ── nav ───────────────────────────────────────────────────

function navItem(path, label, top) {
  const active = selected === path ? ' active' : '';
  const cls    = top ? ' top' : '';
  return '<div class="nav-item' + cls + active + '" onclick="select(\'' + escapeHtml(path) + '\')">' +
    escapeHtml(label) + '</div>';
}

function navSection(label) {
  return '<div class="nav-section">' + escapeHtml(label) + '</div>';
}

function renderNav() {
  let h = '';

  h += navItem('etcd',    'etcd',    true);
  h += navItem('cluster', 'cluster', true);

  if (cfg.cluster_groups && Object.keys(cfg.cluster_groups).length) {
    h += navSection('cluster_groups');
    for (const id of Object.keys(cfg.cluster_groups)) {
      h += navItem('cluster_groups/' + id, id);
    }
  }

  if (cfg.nodes && Object.keys(cfg.nodes).length) {
    h += navSection('nodes');
    for (const id of Object.keys(cfg.nodes)) {
      h += navItem('nodes/' + id, id);
    }
  }

  if (cfg.management_groups && Object.keys(cfg.management_groups).length) {
    h += navSection('management_groups');
    for (const id of Object.keys(cfg.management_groups)) {
      h += navItem('management_groups/' + id, id);
    }
  }

  if (cfg.roles && Object.keys(cfg.roles).length) {
    h += navSection('roles');
    for (const id of Object.keys(cfg.roles)) {
      h += navItem('roles/' + id, id);
    }
  }

  document.getElementById('cfg-nav').innerHTML = h;
}

function renderSettings() {
  const el = document.getElementById('cfg-settings');
  if (!selected) {
    el.innerHTML = '<div class="empty">Select a section</div>';
    return;
  }

  const slash = selected.indexOf('/');
  const section = slash === -1 ? selected : selected.slice(0, slash);
  const id      = slash === -1 ? null     : selected.slice(slash + 1);

  let html = '';
  switch (section) {
    case 'etcd':              html = settingsEtcd();      break;
    case 'cluster':           html = settingsCluster();   break;
    case 'cluster_groups':    html = settingsClusterGroup(id); break;
    case 'nodes':             html = settingsNode(id);    break;
    case 'management_groups': html = settingsMG(id);      break;
    case 'roles':             html = settingsRole(id);    break;
  }

  el.innerHTML = html || '<div class="empty">No data</div>';
}

window.select = function(path) {
  selected = path;
  renderNav();
  renderSettings();
};

// ── init ─────────────────────────────────────────────────

fetch('/api/v1/config')
  .then(r => { if (!r.ok) throw new Error(r.status); return r.json(); })
  .then(data => {
    cfg = data;
    selected = 'etcd';
    renderNav();
    renderSettings();
  })
  .catch(e => {
    document.getElementById('cfg-nav').innerHTML =
      '<div class="empty">Error: ' + escapeHtml(e.message) + '</div>';
  });

const ROLE_ORDER = {viewer:1, operator:2, administrator:3};
function applyNavRole(role) {
  var level = ROLE_ORDER[role] || 0;
  document.querySelectorAll('.nav-icon[data-minrole]').forEach(function(el) {
    var min = ROLE_ORDER[el.dataset.minrole] || 0;
    el.style.display = level >= min ? '' : 'none';
  });
}
(function() {
  var es = new EventSource('/api/v1/stream');
  es.onmessage = function(e) {
    try { applyNavRole(JSON.parse(e.data).current_role || ''); } catch(_) {}
  };
})();
</script>
</body>
</html>`
