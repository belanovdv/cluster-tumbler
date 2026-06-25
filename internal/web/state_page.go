// Package web serves the embedded HTML dashboard and static assets.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed assets/*
var assetsFS embed.FS

func AssetsHandler() http.Handler {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		panic(err)
	}

	return http.StripPrefix("/assets/", http.FileServer(http.FS(sub)))
}

func Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(pageHTML))
	}
}

const pageHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>PT Cluster Tumblers</title>
<link rel="icon" type="image/svg+xml" href="/assets/tumbler_logo_64.svg"/>

<style>
:root {
  --line:#e1e5ee;
  --muted:#66708a;
  --text:#20242c;
  --bg:#ffffff;
  --soft:#f7f8fb;
  --selected:#eef1f7;

  --grey:#e5e7eb;
  --active:#d8f5df;
  --passive:#fff0c2;
  --promoting:#f2b233;
  --demoting:#f2b233;
  --failed:#ffd0d0;

  --ok:#c9f2d3;
  --warning:#f2b233;

  --online:#23b26d;
  --offline:#dc2626;
}

* {
  box-sizing:border-box;
}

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

.logo img {
  width:38px;
  height:38px;
  display:block;
}

.nav-icon {
  width:40px;
  height:40px;
  border-radius:10px;
  display:grid;
  place-items:center;
  text-decoration:none;
}

.nav-icon.active {
  background:var(--selected);
}

.main {
  padding:30px;
  overflow:hidden;
}

.title {
  font-size:26px;
  font-weight:700;
}

.header-row {
  display:flex;
  align-items:baseline;
  gap:24px;
  margin-bottom:20px;
  flex-wrap:wrap;
}

.header-meta {
  font-size:13px;
  font-weight:700;
  display:flex;
  align-items:baseline;
}

.header-user {
  margin-left:auto;
  display:flex;
  align-items:center;
  gap:12px;
  font-size:13px;
  color:var(--muted);
  white-space:nowrap;
}

.logout-btn {
  padding:5px 14px;
  font-size:13px;
  font-weight:600;
  border-radius:6px;
  border:1px solid #363949;
  background:#363949;
  color:#fff;
  cursor:pointer;
  font-family:inherit;
  white-space:nowrap;
}

.logout-btn:hover {
  background:#4a4e64;
  border-color:#4a4e64;
}

.meta {
  display:flex;
  gap:10px;
  margin-bottom:20px;
  color:var(--muted);
  flex-wrap:wrap;
}

.pill {
  border:1px solid #c8d0df;
  border-radius:8px;
  padding:7px 11px;
  background:#fff;
  font-size:14px;
}

.pill.cluster-name {
  font-size:14px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.04em;
  color:var(--text);
}

.meta-plain {
  padding:7px 11px;
  font-size:14px;
  color:var(--muted);
}

.content {
  display:grid;
  grid-template-columns:calc(30ch + 262px) minmax(290px,1fr) 360px;
  gap:22px;
  height:calc(100vh - 132px);
  min-height:560px;
}

.panel {
  border:1px solid var(--line);
  border-radius:14px;
  background:#fff;
  overflow:hidden;
  min-height:0;
}

.panel-header {
  padding:9px 16px;
  border-bottom:1px solid var(--line);
  font-weight:700;
  display:flex;
  justify-content:space-between;
  align-items:center;
  background:#fff;
  color:var(--text);
}

.panel-body {
  padding:12px;
  height:calc(100% - 50px);
  overflow:auto;
  scrollbar-gutter:stable;
}

.group-title {
  font-size:14px;
  text-transform:uppercase;
  letter-spacing:.04em;
  color:var(--text);
  margin:0 6px 4px;
  font-weight:700;
  flex:1;
  min-width:0;
  overflow:hidden;
  text-overflow:ellipsis;
  white-space:nowrap;
}

.failover-badge {
  display:inline-flex;
  align-items:center;
  justify-content:center;
  width:16px;
  height:16px;
  border-radius:3px;
  border:1.5px solid;
  font-size:10px;
  font-weight:700;
  line-height:1;
  margin-right:6px;
  vertical-align:middle;
  cursor:default;
  position:relative;
  top:-1px;
}
.failover-badge.manual {
  border-color:#aaa;
  color:#aaa;
  background:transparent;
}
.failover-badge.auto {
  border-color:#2e7d32;
  color:#2e7d32;
  background:transparent;
}

.group-section {
  font-size:10px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.06em;
  color:var(--muted);
  margin:4px 6px 4px;
  padding:2px 4px;
  text-align:right;
}

.group-mode {
  font-size:10px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.06em;
  color:var(--muted);
  padding:2px 4px;
  margin-left:auto;
  white-space:nowrap;
}

.mg-item {
  margin-left:5px;
  cursor:pointer;
  border:none;
  border-bottom:1px solid #f0f2f6;
  margin-bottom:0;
  display:flex;
  align-items:stretch;
}

.mg-item:last-of-type {
  border-bottom:none;
}

.mg-item:hover {
  background:#f5f7fb;
}

.mg-item.selected {
  background:var(--selected);
  border-bottom:1px solid transparent;
}

.mg-item.selected .mg-controls {
  background:var(--bg);
  padding-left:6px;
}

.mg-row {
  flex:1;
  display:flex;
  align-items:center;
  gap:8px;
  padding:8px 6px 8px 11px;
}

.mg-row-name {
  font-weight:600;
  flex:1;
  min-width:0;
  max-width:30ch;
  overflow:hidden;
  text-overflow:ellipsis;
  white-space:nowrap;
  margin-left:5px;
}

.mg-controls {
  flex:none;
  width:92px;
  box-sizing:border-box;
  display:flex;
  align-items:center;
  padding:0 11px 0 6px;
}

.mg-btn {
  padding:2px 9px;
  font-size:11px;
  border-radius:4px;
  border:1px solid #c8d0df;
  background:#fff;
  cursor:pointer;
  color:var(--text);
  white-space:nowrap;
  line-height:1.6;
}

.mg-btn:hover:not(:disabled) {
  background:var(--soft);
  border-color:#a0abbe;
}

.mg-btn:disabled {
  opacity:0.38;
  cursor:default;
}

.mg-info {
  display:flex;
  gap:8px;
  font-size:13px;
  color:var(--muted);
  white-space:nowrap;
}

.disabled-control .mg-row-name {
  color:var(--muted);
}
.disabled-control .role-name-cell {
  color:var(--muted);
}
.disabled-control .badge {
  background:var(--grey);
  color:var(--muted);
}

.mg-info-desired {
  display:inline-block;
  width:6ch;
}
.mg-info-priority {
  display:inline-block;
  width:3ch;
  text-align:right;
  font-variant-numeric:tabular-nums;
}

.health-icon {
  width:16px;
  height:16px;
  flex:0 0 auto;
  display:block;
}

.mg-row .badge, .roles-row .badge {
  border-radius:999px;
  border:none;
  width:90px;
  justify-content:center;
  font-size:13px;
}

.mg-name {
  font-weight:700;
  margin-bottom:7px;
}

.badges {
  display:flex;
  flex-wrap:wrap;
  gap:5px;
}

.badge {
  display:inline-flex;
  align-items:center;
  padding:3px 8px;
  border-radius:999px;
  font-size:12px;
  border:1px solid rgba(0,0,0,.06);
  color:#394150;
}

.state-active { background:var(--active); }
.state-passive { background:var(--passive); }
.state-promoting { background:var(--promoting); }
.state-demoting  { background:var(--demoting); }
.state-failed { background:var(--failed); }

.health-ok { background:var(--ok); }
.health-warning { background:var(--warning); }
.health-failed { background:var(--failed); }

.ctrl-badge-disabled {
  background:var(--grey);
  color:var(--muted);
}

.ctrl-badge-enabled {
  background:transparent;
  color:var(--muted);
}

.group-top {
  padding:24px 0 8px;
  border-bottom:1px solid var(--line);
  margin-bottom:0;
  display:flex;
  align-items:baseline;
}
.group-top:not(:first-child) {
  margin-top:12px;
}

.details-top {
  margin-bottom:20px;
  padding:12px 6px 16px;
  border-bottom:1px solid var(--line);
  display:flex;
  align-items:center;
  gap:8px;
}

.details-heading {
  font-size:14px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.04em;
  color:var(--text);
  margin:0;
  width:260px;
  flex-shrink:0;
  overflow:hidden;
  text-overflow:ellipsis;
  white-space:nowrap;
}

.details-controls {
  display:flex;
  align-items:center;
  gap:8px;
  flex:1;
}

.details-actions {
  display:flex;
  align-items:center;
  gap:24px;
  flex-wrap:wrap;
}

.details-action-group {
  display:flex;
  align-items:center;
  gap:15px;
}

.details-action-label {
  font-size:12px;
  color:var(--muted);
  text-transform:uppercase;
  letter-spacing:.04em;
  font-weight:700;
  white-space:nowrap;
  display:inline-block;
  width:190px;
}

.details-action-btn {
  padding:5px 14px;
  font-size:13px;
  font-weight:600;
  border-radius:6px;
  border:1px solid #363949;
  background:#363949;
  cursor:pointer;
  color:#fff;
  white-space:nowrap;
  width:120px;
  text-align:center;
}

.details-action-btn:hover:not(:disabled) {
  background:#4a4e64;
  border-color:#4a4e64;
}

.details-action-btn:disabled {
  opacity:0.35;
  cursor:default;
}

.sum-panels {
  display:grid;
  grid-template-columns:1fr 1fr;
  gap:16px;
  margin-bottom:22px;
}

.sum-panel {
  border:1px solid var(--line);
  border-radius:8px;
  overflow:hidden;
}

.sum-panel-hdr {
  padding:7px 12px;
  background:var(--soft);
  font-weight:700;
  font-size:13px;
  border-bottom:1px solid var(--line);
}

.sum-panel-sub {
  padding:5px 12px;
  border-bottom:1px solid var(--line);
  font-size:11px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.04em;
  color:var(--muted);
}

.sum-hdr-pre {
  color:var(--muted);
  font-weight:400;
}

.sum-panel-body {
  padding:10px 12px;
}

.sum-kv {
  display:flex;
  gap:6px;
  padding:2px 0;
  font-size:12px;
}

.sum-kv-k {
  color:var(--muted);
  width:120px;
  flex:0 0 auto;
}

.sum-kv-v {
  color:var(--text);
  word-break:break-word;
}

.sum-kv-v-trunc {
  color:var(--text);
  overflow:hidden;
  text-overflow:ellipsis;
  white-space:nowrap;
  min-width:0;
}

.details-title {
  font-size:21px;
  font-weight:700;
  margin:0 0 14px;
}

.section {
  margin-bottom:22px;
}

.section-title {
  color:var(--muted);
  font-size:12px;
  text-transform:uppercase;
  letter-spacing:.04em;
  font-weight:700;
  margin-bottom:9px;
}

.kv {
  display:grid;
  grid-template-columns:105px 1fr;
  gap:10px;
  border-bottom:1px solid #f0f2f6;
  padding:8px 0;
}

.kv-key {
  color:var(--muted);
}

.roles-layout {
  display:grid;
  grid-template-columns:3fr 2fr;
  gap:12px;
  align-items:start;
}

.details-main {
  flex:1;
  min-height:0;
  display:grid;
  grid-template-columns:3fr 2fr;
  gap:12px;
  overflow:hidden;
  padding:12px;
}

.details-left-col {
  overflow:auto;
  scrollbar-gutter:stable;
  min-height:0;
}

.details-right-col {
  display:flex;
  flex-direction:column;
  gap:12px;
  min-width:0;
  min-height:0;
  overflow:hidden;
}

.details-right-col > .sum-panel {
  flex:0 0 auto;
}

.roles-table {
  border:1px solid var(--line);
  border-radius:8px;
  overflow:hidden;
}

.roles-node-hdr {
  padding:7px 12px;
  background:var(--soft);
  font-weight:700;
  font-size:13px;
  border-bottom:1px solid var(--line);
}

.roles-thead {
  display:grid;
  grid-template-columns:16px 92px 1fr 4ch 104px;
  gap:4px;
  padding:5px 12px;
  border-bottom:1px solid var(--line);
  font-size:11px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.04em;
  color:var(--muted);
}

.roles-row {
  display:grid;
  grid-template-columns:16px 92px 1fr 4ch 104px;
  padding:7px 12px;
  border-bottom:1px solid #f0f2f6;
  cursor:pointer;
  align-items:center;
  font-size:13px;
  gap:4px;
}

.roles-row:last-child { border-bottom:none; }
.roles-row:hover { background:#f5f7fb; }
.roles-row.selected { background:var(--selected); }

.roles-detail {
  border:1px solid var(--line);
  border-radius:8px;
  overflow:hidden;
  display:flex;
  flex-direction:column;
  min-width:0;
  flex:1;
  min-height:0;
}

.roles-detail-hdr {
  padding:7px 12px;
  background:var(--soft);
  font-weight:700;
  font-size:13px;
  border-bottom:1px solid var(--line);
  flex:0 0 auto;
}

.roles-detail-meta {
  padding:5px 12px;
  border-bottom:1px solid var(--line);
  font-size:11px;
  font-weight:700;
  text-transform:uppercase;
  letter-spacing:.04em;
  color:var(--muted);
  flex:0 0 auto;
}

.roles-detail-pre {
  margin:0;
  padding:12px;
  font-size:12px;
  line-height:1.55;
  white-space:pre;
  background:none;
  border-radius:0;
  overflow:auto;
  flex:1 1 auto;
  min-height:0;
}

.node-card {
  border:1px solid var(--line);
  border-radius:11px;
  margin-bottom:12px;
  overflow:hidden;
}

.node-header {
  padding:10px 12px;
  background:var(--soft);
  font-weight:700;
  border-bottom:1px solid var(--line);
}

.role-row {
  display:grid;
  grid-template-columns:145px 1fr;
  gap:10px;
  padding:10px 12px;
  border-bottom:1px solid #f0f2f6;
}

.role-row:last-child {
  border-bottom:none;
}

.role-name {
  font-weight:600;
}

.crown-placeholder {
  width:14px;
  height:14px;
  flex:0 0 auto;
}

.status-dot {
  width:10px;
  height:10px;
  border-radius:999px;
  flex:0 0 auto;
}

.status-dot.online {
  background:var(--online);
  box-shadow:0 0 0 3px rgba(35,178,109,.12);
}

.status-dot.offline {
  background:var(--offline);
  box-shadow:0 0 0 3px rgba(220,38,38,.12);
}

.agent-list {
  margin-bottom:12px;
}

.agent-item {
  display:flex;
  align-items:center;
  gap:7px;
  padding:8px 12px;
  cursor:pointer;
  border-bottom:1px solid #f0f2f6;
}

.agent-item:last-child { border-bottom:none; }
.agent-item:hover { background:#f5f7fb; }
.agent-item.selected { background:var(--selected); }

.agent-item-name {
  flex:1;
  font-weight:600;
  font-size:13px;
}

.agent-remove-btn {
  margin-top:12px;
  padding:7px 18px;
  font-size:13px;
  font-weight:600;
  border-radius:6px;
  border:1px solid #b91c1c;
  background:#b91c1c;
  color:#fff;
  cursor:pointer;
  font-family:inherit;
  width:100%;
}

.agent-remove-btn:hover {
  background:#991b1b;
  border-color:#991b1b;
}

.empty {
  color:var(--muted);
  padding:18px;
}

.muted {
  color:var(--muted);
}

.role-name-cell {
  overflow:hidden;
  text-overflow:ellipsis;
  white-space:nowrap;
  max-width:30ch;
}

#details {
  display:flex;
  flex-direction:column;
  overflow:hidden;
  padding:0;
}

.details-sticky {
  padding:12px 12px 0;
  flex:0 0 auto;
}

.details-scroll {
  flex:1;
  overflow:auto;
  padding:0 12px 12px;
  scrollbar-gutter:stable;
}

pre {
  margin:0;
  padding:9px;
  background:var(--soft);
  border-radius:8px;
  overflow:auto;
  font-size:12px;
  line-height:1.35;
}
</style>
</head>

<body>
<div class="layout">
  <aside class="rail">
    <div class="logo" title="PT">
      <img src="assets/brand-icon.svg" alt="PT"/>
    </div>

    <a class="nav-icon active" href="/" title="View" data-minrole="viewer">
      <img src="assets/node-tree_16.svg" alt="View" width="16" height="16"/>
    </a>
    <a class="nav-icon" href="/config" title="Config" data-minrole="operator">
      <img src="assets/config_24.svg" alt="Config" width="24" height="24"/>
    </a>
    <a class="nav-icon" href="/users" title="Users" data-minrole="administrator">
      <img src="assets/user-badge-gear_24.svg" alt="Users" width="24" height="24"/>
    </a>
  </aside>

  <main class="main">
    <div class="header-row">
      <span class="title">PT Cluster Tumblers</span>
      <span class="header-meta" id="header-meta"></span>
      <span class="header-user" id="header-user"></span>
    </div>

    <div class="content">
      <section class="panel">
        <div class="panel-header">Cluster Groups</div>
        <div class="panel-body" id="groups"></div>
      </section>

      <section class="panel">
        <div class="panel-header">Management Group</div>
        <div class="panel-body" id="details"></div>
      </section>

      <section class="panel">
        <div class="panel-header">Agent Registry</div>
        <div class="panel-body" id="registry"></div>
      </section>
    </div>
  </main>
</div>

<script>
let state = null;
let currentRole = '';
let selected = null;
let selectedRole = null;
let selectedAgent = null;

function escapeHtml(s) {
  return String(s)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

function displayName(obj, fallback) {
	if (obj && obj.name) {
		return obj.name;
	}
	return fallback || "";
}

function secondaryID(obj, fallback) {
	const id = obj && obj.id ? obj.id : fallback;
	const name = displayName(obj, fallback);

	if (!id || id === name) {
		return "";
	}

	return id;
}

function titleWithID(obj, fallback) {
	const name = displayName(obj, fallback);
	const id = secondaryID(obj, fallback);

	if (!id) {
		return escapeHtml(name);
	}

	return escapeHtml(name) + '<div class="muted">' + escapeHtml(id) + '</div>';
}

function findNodeMeta(nodeName) {
	const groups = state.cluster.groups || {};

	for (const groupName of Object.keys(groups)) {
		const mgs = groups[groupName].management_groups || {};

		for (const mgName of Object.keys(mgs)) {
			const nodes = mgs[mgName].nodes || {};
			if (nodes[nodeName]) {
				return nodes[nodeName];
			}
		}
	}

	return { id: nodeName, name: nodeName };
}

function badge(label, value, kind) {
  const safe = value || "unknown";
  return '<span class="badge ' + kind + '-' + safe + '">' + label + ': ' + escapeHtml(safe) + '</span>';
}

function docState(doc) {
  return doc && doc.state ? doc.state : "";
}

function docStatus(doc) {
  return doc && doc.health ? doc.health : "";
}

function jsonBlock(obj) {
  if (!obj) {
    return '<span class="muted">-</span>';
  }
  return '<pre>' + escapeHtml(JSON.stringify(obj, null, 2)) + '</pre>';
}

function loadDefaultSelection() {
  const groups = state.cluster.groups || {};
  for (const groupName of Object.keys(groups)) {
    const mgs = groups[groupName].management_groups || {};
    for (const mgName of Object.keys(mgs)) {
      selected = { groupName, mgName };
      return;
    }
  }
}

function renderMeta() {
  const name = displayName(state.cluster, state.cluster.id || "-");
  const ver  = state.cluster.version;
  let html = '<span class="sum-hdr-pre">cluster name: </span>' + escapeHtml(name);
  if (ver) html += '<span class="sum-hdr-pre" style="margin-left:16px">version: </span>' + escapeHtml(ver);
  document.getElementById("header-meta").innerHTML = html;
}

const ROLE_ORDER = {viewer:1, operator:2, administrator:3};

function applyNavRole(role) {
  var level = ROLE_ORDER[role] || 0;
  document.querySelectorAll('.nav-icon[data-minrole]').forEach(function(el) {
    var min = ROLE_ORDER[el.dataset.minrole] || 0;
    el.style.display = level >= min ? '' : 'none';
  });
}

function renderUser() {
  const el = document.getElementById('header-user');
  const user = state && state.current_user;
  currentRole = (state && state.current_role) || '';
  applyNavRole(currentRole);
  if (!user) { el.innerHTML = ''; return; }
  el.innerHTML = '<span class="sum-hdr-pre">user: </span><b>' + escapeHtml(user) + '</b>' +
    '<button class="logout-btn" onclick="logout()">Logout</button>';
}

async function logout() {
  try { await fetch('/api/v1/logout', {method:'POST'}); } catch(e) {}
  window.location.href = '/login';
}

function mgDisplayName(mg, mgName) {
  const nodes = mg.nodes || {};
  const nodeKeys = Object.keys(nodes);
  if (nodeKeys.length === 1 && nodeKeys[0] === mgName) {
    const node = nodes[nodeKeys[0]];
    if (node && node.name && node.name !== mgName) return node.name;
  }
  return displayName(mg, mgName);
}

function healthIcon(h, state) {
  if (state === 'promoting' || state === 'demoting') {
    return '<img class="health-icon" src="/assets/progress_ring.svg" width="16" height="16" alt="' + escapeHtml(state) + '" title="' + escapeHtml(state) + '">';
  }
  const icons = { ok:'ok_16.svg', warning:'warn_16.svg', failed:'error_16.svg' };
  const src = '/assets/' + (icons[h] || 'unknown_16.svg');
  return '<img class="health-icon" src="' + src + '" width="16" height="16" alt="' + escapeHtml(h) + '" title="' + escapeHtml(h) + '">';
}

function renderMGItem(groupName, mgName, mg) {
  const isSelected = selected && selected.groupName === groupName && selected.mgName === mgName;
  const unmanaged = mg.desired && !mg.desired.managed;
  const health = docStatus(mg.state) || "unknown";
  const st     = docState(mg.state)  || "unknown";
  const desiredVal = docState(mg.desired) || '-';
  const priority   = (mg.config && mg.config.priority != null) ? mg.config.priority : '-';
  let h = '<div class="mg-item' + (isSelected ? ' selected' : '') + (unmanaged ? ' disabled-control' : '') + '" onclick="selectMG(\'' + escapeHtml(groupName) + '\', \'' + escapeHtml(mgName) + '\')">';
  h += '<div class="mg-row">';
  h += healthIcon(health, st);
  h += '<span class="badge state-' + st + '">' + escapeHtml(st) + '</span>';
  h += '<span class="mg-row-name">' + escapeHtml(mgDisplayName(mg, mgName)) + '</span>';
  h += '</div>';
  h += '<div class="mg-controls">';
  h += '<span class="mg-info"><span title="desired" class="mg-info-desired">' + escapeHtml(desiredVal) + '</span><span title="priority" class="mg-info-priority">' + priority + '</span></span>';
  h += '</div>';
  h += '</div>';
  return h;
}

function renderGroups() {
  const el = document.getElementById("groups");
  const groups = state.cluster.groups || {};
  let html = "";

  for (const groupName of Object.keys(groups)) {
    const group = groups[groupName];
    const failoverMode = (state.cluster.failover_mode || '').replace('_', '-');
    const badgeCls = failoverMode === 'auto' ? 'auto' : 'manual';
    const badgeLetter = failoverMode === 'auto' ? 'A' : 'M';
    const badgeTip = 'failover mode: ' + (failoverMode || 'manual');
    const badge = '<span class="failover-badge ' + badgeCls + '" title="' + badgeTip + '">' + badgeLetter + '</span>';

    const mgs = group.management_groups || {};
    const apMGs = [];
    const aaMGs = [];
    for (const mgName of Object.keys(mgs)) {
      if (mgs[mgName].mode === 'active_active') {
        aaMGs.push(mgName);
      } else {
        apMGs.push(mgName);
      }
    }

    const mixed = apMGs.length > 0 && aaMGs.length > 0;

    html += '<div class="group-top"><div class="group-title">' + badge + escapeHtml(displayName(group, groupName)) + '</div></div>';

    if (apMGs.length > 0) {
      if (mixed) html += '<div class="group-section">active-passive</div>';
      for (const mgName of apMGs) {
        html += renderMGItem(groupName, mgName, mgs[mgName]);
      }
    }
    if (aaMGs.length > 0) {
      if (mixed) html += '<div class="group-section">active-active</div>';
      for (const mgName of aaMGs) {
        html += renderMGItem(groupName, mgName, mgs[mgName]);
      }
    }
  }

  el.innerHTML = html || '<div class="empty">No groups</div>';
}

window.selectMG = function(groupName, mgName) {
  selected = { groupName, mgName };
  selectedRole = null;
  renderGroups();
  renderDetails();
};

window.selectRole = function(groupName, mgName, nodeName, roleName) {
  selectedRole = { groupName, mgName, nodeName, roleName };
  renderDetails();
};

window.selectAgent = function(nodeName) {
  selectedAgent = nodeName;
  renderRegistry();
};

function formatDetails(detailsStr) {
  if (!detailsStr) return '(no details)';
  try {
    const d = JSON.parse(detailsStr);
    const lines = [];
    function addField(label, value) {
      lines.push(label + ':');
      lines.push(...String(value).split('\n').filter(l => l));
    }
    if (d.error_type)                             addField('Error type', d.error_type);
    if (d.exit_code != null && d.exit_code !== 0) addField('Exit code',  d.exit_code);
    if (d.error)                                  addField('Error',      d.error);
    if (d.message)                                addField('Message',    d.message);
    return lines.length ? lines.join('\n') : JSON.stringify(d, null, 2);
  } catch (e) {
    return detailsStr;
  }
}

function renderDetails() {
  const el = document.getElementById("details");

  if (!selected) {
    el.innerHTML = '<div class="empty">No management group selected</div>';
    return;
  }

  const group     = state.cluster.groups[selected.groupName];
  const mg        = group.management_groups[selected.mgName];

  if (!selectedRole || selectedRole.groupName !== selected.groupName || selectedRole.mgName !== selected.mgName) {
    const _nodes = mg.nodes || {};
    outer: for (const _nodeName of Object.keys(_nodes)) {
      for (const _roleName of Object.keys((_nodes[_nodeName].roles || {}))) {
        selectedRole = { groupName: selected.groupName, mgName: selected.mgName, nodeName: _nodeName, roleName: _roleName };
        break outer;
      }
    }
  }

  const stateCtrl = mg.controls && mg.controls.state;

  const groupLabel = escapeHtml(displayName(group, selected.groupName));
  const mgLabel    = escapeHtml(mgDisplayName(mg, selected.mgName));

  const stateVal   = docState(mg.state)   || '-';
  const desiredVal = docState(mg.desired) || '-';
  const healthVal  = docStatus(mg.state)  || '-';
  const priority   = (mg.config && mg.config.priority != null) ? mg.config.priority : '-';
  const managed    = (mg.desired && mg.desired.managed) ? 'true' : 'false';

  const mgUpdated  = (mg.state && mg.state.updated_at)
    ? mg.state.updated_at.replace('T', ' ').replace(/\.\d+Z$/, ' UTC')
    : '-';
  const mgNodeIDs  = Object.keys(mg.nodes || {}).join(', ') || '-';

  const cgMGs      = Object.keys(group.management_groups || {});
  const cgMGNames  = cgMGs.join(', ') || '-';
  const cgFailover = (state.cluster.failover_mode) || '-';
  const cgActive   = cgMGs.filter(n => docState(group.management_groups[n].state) === 'active').join(', ') || '-';
  const cgSwitchover = group.switchover || {phase: 'none'};
  const cgUpdatedRaw = cgMGs.reduce((max, n) => {
    const t = group.management_groups[n].state && group.management_groups[n].state.updated_at;
    return (t && t > max) ? t : max;
  }, '');
  const cgUpdated  = cgUpdatedRaw
    ? cgUpdatedRaw.replace('T', ' ').replace(/\.\d+Z$/, ' UTC')
    : '-';

  const sumKV = (k, v) =>
    '<div class="sum-kv"><span class="sum-kv-k">' + k + '</span><span class="sum-kv-v">' + escapeHtml(String(v)) + '</span></div>';

  const mgmtCtrl = mg.controls && mg.controls.management;

  const stateLabel = stateCtrl
    ? (stateCtrl.action === 'promote' ? 'Set group active' : 'Set group passive')
    : '';
  const mgmtLabel = mgmtCtrl
    ? (mgmtCtrl.action === 'enable' ? 'enable Agent control' : 'disable Agent control')
    : '';

  let html = '';

  const canControl = currentRole !== 'viewer';

  html += '<div class="details-sticky">';
  html += '<div class="details-top">';
  if (stateCtrl && canControl) {
    html += '<button class="details-action-btn" title="' + escapeHtml(stateLabel) + '" ' + (stateCtrl.available ? '' : 'disabled') +
      ' onclick="sendCmd(\'' + escapeHtml(selected.groupName) + '\',\'' + escapeHtml(selected.mgName) + '\',\'' + escapeHtml(stateCtrl.action) + '\')">' +
      escapeHtml(stateCtrl.action.replace(/_/g, ' ')) + '</button>';
  }
  html += '<span class="details-heading">' + mgLabel + '</span>';
  if (mgmtCtrl && canControl) {
    html += '<button class="details-action-btn" style="margin-left:auto" title="' + escapeHtml(mgmtLabel) + '" ' + (mgmtCtrl.available ? '' : 'disabled') +
      ' onclick="sendCmd(\'' + escapeHtml(selected.groupName) + '\',\'' + escapeHtml(selected.mgName) + '\',\'' + escapeHtml(mgmtCtrl.action) + '\')">' +
      escapeHtml(mgmtCtrl.action.replace(/_/g, ' ')) + '</button>';
  }
  html += '</div>';
  html += '</div>'; // details-sticky

  const nodes     = mg.nodes || {};
  const nodeNames = Object.keys(nodes);

  html += '<div class="details-main">';

  // Left column: Nodes / Roles - own scroll
  html += '<div class="details-left-col">';
  html += '<div class="section-title" style="margin-bottom:9px">Nodes / Roles</div>';
  html += '<div class="roles-table">';
  if (nodeNames.length === 0) {
    html += '<div class="empty">No nodes</div>';
  }
  const mgUnmanaged = mg.desired && !mg.desired.managed;
  for (const nodeName of nodeNames) {
    const node      = nodes[nodeName];
    const roleNames = Object.keys(node.roles || {}).sort((a, b) =>
      (node.roles[a].order || 999) - (node.roles[b].order || 999));
    html += '<div class="roles-node-hdr">' + escapeHtml(displayName(node, nodeName)) + '</div>';
    html += '<div class="roles-thead"><div></div><div style="padding-left:8px">Actual</div><div>Role</div><div title="Order">O</div><div>Mode</div></div>';
    for (const roleName of roleNames) {
      const role    = node.roles[roleName];
      const rState  = docState(role.state)  || '-';
      const rHealth = docStatus(role.state) || 'unknown';
      const rMode   = (role.mode || 'active_passive').replace(/_/g, '-');
      const isSelRole = selectedRole &&
        selectedRole.groupName === selected.groupName &&
        selectedRole.mgName    === selected.mgName &&
        selectedRole.nodeName  === nodeName &&
        selectedRole.roleName  === roleName;
      html += '<div class="roles-row' + (isSelRole ? ' selected' : '') + (mgUnmanaged ? ' disabled-control' : '') + '"' +
        ' onclick="selectRole(\'' + escapeHtml(selected.groupName) + '\',\'' + escapeHtml(selected.mgName) + '\',\'' + escapeHtml(nodeName) + '\',\'' + escapeHtml(roleName) + '\')">';
      const rOrder = role.order || 999;
      const rOrderLabel = rOrder === 999 ? 'last' : String(rOrder);
      html += healthIcon(rHealth, rState);
      html += '<span class="badge state-' + rState + '">' + escapeHtml(rState) + '</span>';
      html += '<div class="role-name-cell">' + escapeHtml(displayName(role, roleName)) + '</div>';
      html += '<div class="muted" title="Order: ' + rOrder + '">' + escapeHtml(rOrderLabel) + '</div>';
      html += '<div class="muted">' + escapeHtml(rMode) + '</div>';
      html += '</div>';
    }
  }
  html += '</div>'; // roles-table
  html += '</div>'; // details-left-col

  // Right column: switchover + health details - no outer scroll, fills height
  html += '<div class="details-right-col">';

  // Switchover panel
  const swPhase    = cgSwitchover.phase || 'none';
  const swTargets  = 'from: ' + (cgSwitchover.from || '-') + '  to: ' + (cgSwitchover.to || '-');
  const swStarted  = cgSwitchover.started
    ? cgSwitchover.started.replace('T', ' ').replace(/\.\d+Z$/, ' UTC')
    : '-';
  const swDeadline = cgSwitchover.deadline
    ? Math.max(0, Math.round((new Date(cgSwitchover.deadline) - Date.now()) / 1000)) + 's remaining'
    : '-';

  html += '<div class="sum-panel">';
  html += '<div class="sum-panel-hdr"><span class="sum-hdr-pre">switchover phase: </span>' + groupLabel + '</div>';
  html += '<div class="sum-panel-body">';
  html += sumKV('switchover.phase',    swPhase);
  html += sumKV('switchover.targets',  swTargets);
  html += sumKV('switchover.started',  swStarted);
  html += sumKV('switchover.deadline', swDeadline);
  html += '</div>';
  html += '</div>'; // sum-panel switchover

  // health details
  const hasSelRole = selectedRole &&
    selectedRole.groupName === selected.groupName &&
    selectedRole.mgName    === selected.mgName;
  const hdNodeLabel = hasSelRole
    ? displayName(nodes[selectedRole.nodeName], selectedRole.nodeName) + ' / ' + selectedRole.roleName
    : '-';
  html += '<div class="roles-detail">';
  html += '<div class="roles-detail-hdr"><span class="sum-hdr-pre">health details: </span>' + escapeHtml(hdNodeLabel) + '</div>';
  if (hasSelRole) {
    const selNode = nodes[selectedRole.nodeName];
    const selRole = selNode && (selNode.roles || {})[selectedRole.roleName];
    const updatedAt = selRole && selRole.state && selRole.state.updated_at
      ? selRole.state.updated_at.replace('T', ' ').replace(/\.\d+Z$/, ' UTC')
      : '-';
    html += '<div class="roles-detail-meta">LAST CHANGED: ' + escapeHtml(updatedAt) + '</div>';
    const detailText = formatDetails(selRole && selRole.state && selRole.state.details);
    html += '<pre class="roles-detail-pre">' + escapeHtml(detailText) + '</pre>';
  } else {
    html += '<div class="roles-detail-meta">LAST CHANGED: -</div>';
    html += '<div class="empty">Select a role</div>';
  }
  html += '</div>'; // roles-detail

  html += '</div>'; // details-right-col

  html += '</div>'; // details-main

  el.innerHTML = html;
}

function renderRegistry() {
  const el = document.getElementById("registry");
  const registry = state.cluster.registry || {};
  const sessions = state.cluster.session || {};
  const nodeNames = Object.keys(registry);

  if (nodeNames.length === 0) {
    el.innerHTML = '<div class="empty">No registered agents</div>';
    return;
  }

  const leaderID = state.cluster.leadership && state.cluster.leadership.owner_node_id;

  if (!selectedAgent || !registry[selectedAgent]) {
    selectedAgent = nodeNames[0];
  }

  const reg = registry[selectedAgent];
  const agentName = (reg && reg.name) ? reg.name : selectedAgent;
  const agKV = (k, v) =>
    '<div class="sum-kv"><span class="sum-kv-k">' + k + '</span><span class="sum-kv-v">' + escapeHtml(String(v)) + '</span></div>';
  const agKVTrunc = (k, v) =>
    '<div class="sum-kv"><span class="sum-kv-k">' + k + '</span><span class="sum-kv-v-trunc" title="' + escapeHtml(String(v)) + '">' + escapeHtml(String(v)) + '</span></div>';

  let html = '';

  // Selector list
  html += '<div class="agent-list">';
  for (const nodeName of nodeNames) {
    const r = registry[nodeName];
    const online   = !!sessions[nodeName];
    const isLeader = nodeName === leaderID;
    const isSel    = nodeName === selectedAgent;
    const label    = (r && r.name) ? r.name : nodeName;
    const crown    = isLeader
      ? '<img src="/assets/crown_icon_64.svg" width="14" height="14" title="leader" style="flex:0 0 auto">'
      : '<span class="crown-placeholder"></span>';
    html += '<div class="agent-item' + (isSel ? ' selected' : '') + '" onclick="selectAgent(\'' + escapeHtml(nodeName) + '\')">';
    html += crown;
    html += '<span class="agent-item-name">' + escapeHtml(label) + '</span>';
    html += '<div class="status-dot ' + (online ? 'online' : 'offline') + '" title="' + (online ? 'online' : 'offline') + '"></div>';
    html += '</div>';
  }
  html += '</div>';

  // Details panel
  html += '<div class="sum-panel">';
  html += '<div class="sum-panel-hdr"><span class="sum-hdr-pre">agent details: </span>' + escapeHtml(agentName) + '</div>';
  html += '<div class="sum-panel-body">';
  html += agKV('node_id',            (reg && reg.id)         || '-');
  html += agKV('version',            (reg && reg.version)    || '-');
  html += agKV('ipv4',               (reg && reg.ipv4)       || '-');
  html += agKV('hostname',           (reg && reg.hostname)   || '-');
  html += agKVTrunc('management groups', (reg && reg.management_groups && reg.management_groups.join(', ')) || '-');
  html += agKVTrunc('roles',             (reg && reg.roles && reg.roles.join(', ')) || '-');
  const agOnline = !!sessions[selectedAgent];
  const onlineFromVal = agOnline && reg && reg.updated_at
    ? reg.updated_at.replace('T', ' ').replace(/\.\d+Z$/, ' UTC')
    : 'offline';
  html += agKV('online from', onlineFromVal);
  html += '</div>';
  html += '</div>';

  if (!agOnline && currentRole !== 'viewer') {
    html += '<button class="agent-remove-btn" onclick="removeNode(\'' + escapeHtml(selectedAgent) + '\')">Remove node</button>';
  }

  el.innerHTML = html;
}

function render(data) {
  state = data;
  if (!selected) {
    loadDefaultSelection();
  }
  renderMeta();
  renderUser();
  renderGroups();
  renderDetails();
  renderRegistry();
}

const es = new EventSource('/api/v1/stream');

es.onmessage = (e) => {
  try {
    render(JSON.parse(e.data));
  } catch (err) {
    console.error('failed to parse state event', err);
  }
};

es.onerror = () => {
  console.warn('SSE disconnected');
};

// Tick every second to keep switchover deadline countdown current between SSE events.
setInterval(() => {
  if (!state || !selected) return;
  const cg = state.cluster.groups && state.cluster.groups[selected.groupName];
  if (cg && cg.switchover && cg.switchover.deadline) renderDetails();
}, 1000);

window.removeNode = function(nodeId) {
  const reg = state && state.cluster && state.cluster.registry && state.cluster.registry[nodeId];
  const label = (reg && reg.name) ? reg.name : nodeId;
  if (!confirm('Remove node "' + label + '" from registry?\nThe agent must be offline and will no longer be tracked.')) return;
  fetch('/api/v1/commands', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ type: 'remove_node', node_id: nodeId })
  })
  .then(r => r.json().then(body => ({ ok: r.ok, body })))
  .then(({ ok, body }) => {
    if (!ok) alert('Failed to remove node: ' + (body.error || JSON.stringify(body)));
    else console.log('remove_node accepted:', body);
  })
  .catch(e => alert('Request error: ' + e));
};

window.sendCmd = function(clusterGroup, managementGroup, action) {
  fetch('/api/v1/commands', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ type: action, cluster_group: clusterGroup, management_group: managementGroup })
  })
  .then(r => r.json().then(body => ({ ok: r.ok, body })))
  .then(({ ok, body }) => {
    if (!ok) console.error('command failed:', body);
    else console.log('command accepted:', body);
  })
  .catch(e => console.error('command error:', e));
};
</script>
</body>
</html>`
