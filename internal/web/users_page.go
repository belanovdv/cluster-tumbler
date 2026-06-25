package web

import "net/http"

func UsersHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(usersPageHTML))
	}
}

const usersPageHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>PT Cluster Tumblers - Users</title>
<link rel="icon" type="image/svg+xml" href="/assets/tumbler_logo_64.svg"/>

<style>
:root {
  --line:#e1e5ee;
  --muted:#66708a;
  --text:#20242c;
  --bg:#ffffff;
  --soft:#f7f8fb;
  --selected:#eef1f7;
  --error-bg:#fef2f2;
  --error-text:#b91c1c;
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
}

.header-row {
  display:flex;
  align-items:baseline;
  gap:24px;
  margin-bottom:20px;
  flex-wrap:wrap;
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

.logout-btn:hover { background:#4a4e64; border-color:#4a4e64; }

.content {
  display:grid;
  grid-template-columns:240px 1fr;
  gap:20px;
  height:calc(100vh - 110px);
  min-height:400px;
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
  padding:9px 16px;
  border-bottom:1px solid var(--line);
  font-weight:700;
  display:flex;
  justify-content:space-between;
  align-items:center;
  background:#fff;
  flex-shrink:0;
}

.panel-body {
  padding:8px;
  overflow-y:auto;
  flex:1;
  scrollbar-gutter:stable;
}

.user-item {
  padding:8px 12px;
  border-radius:8px;
  cursor:pointer;
  display:flex;
  flex-direction:column;
  gap:2px;
}

.user-item:hover { background:var(--soft); }
.user-item.selected { background:var(--selected); }

.user-item-name {
  font-size:14px;
  font-weight:600;
}

.user-item-role {
  font-size:12px;
  color:var(--muted);
}

.add-btn {
  padding:4px 10px;
  font-size:12px;
  font-weight:600;
  border-radius:6px;
  border:1px solid #363949;
  background:#363949;
  color:#fff;
  cursor:pointer;
  font-family:inherit;
}

.add-btn:hover { background:#4a4e64; border-color:#4a4e64; }

.form-wrap {
  padding:20px 24px;
}

.field { margin-bottom:16px; }

label {
  display:block;
  font-size:13px;
  font-weight:500;
  color:var(--muted);
  margin-bottom:5px;
}

input[type=text], input[type=password], select {
  width:100%;
  padding:8px 12px;
  border:1px solid var(--line);
  border-radius:7px;
  font-size:14px;
  color:var(--text);
  background:var(--bg);
  outline:none;
  font-family:inherit;
  appearance:none;
}

input[readonly] {
  background:var(--soft);
  color:var(--muted);
}

select {
  background-image:url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' viewBox='0 0 12 12'%3E%3Cpath fill='%2366708a' d='M6 8L1 3h10z'/%3E%3C/svg%3E");
  background-repeat:no-repeat;
  background-position:right 10px center;
  padding-right:28px;
}

.form-actions {
  display:flex;
  gap:8px;
  margin-top:20px;
}

.action-btn {
  padding:5px 14px;
  font-size:13px;
  font-weight:600;
  border-radius:6px;
  border:1px solid #363949;
  background:#363949;
  color:#fff;
  cursor:pointer;
  font-family:inherit;
}

.action-btn:hover { background:#4a4e64; border-color:#4a4e64; }
.action-btn:disabled { opacity:0.35; cursor:default; }

.cancel-btn {
  padding:5px 14px;
  font-size:13px;
  font-weight:600;
  border-radius:6px;
  border:1px solid var(--line);
  background:var(--bg);
  color:var(--text);
  cursor:pointer;
  font-family:inherit;
}

.cancel-btn:hover { background:var(--soft); }

.delete-btn {
  padding:5px 14px;
  font-size:13px;
  font-weight:600;
  border-radius:6px;
  border:1px solid #dc2626;
  background:#fff;
  color:#dc2626;
  cursor:pointer;
  font-family:inherit;
  margin-left:auto;
}

.delete-btn:hover { background:#fef2f2; }
.delete-btn:disabled { opacity:0.35; cursor:default; }

.error-msg {
  display:none;
  background:var(--error-bg);
  color:var(--error-text);
  border-radius:7px;
  padding:8px 12px;
  font-size:13px;
  margin-top:12px;
}

.ok-msg {
  display:none;
  background:#f0fdf4;
  color:#166534;
  border-radius:7px;
  padding:8px 12px;
  font-size:13px;
  margin-top:12px;
}

.empty {
  padding:12px;
  color:var(--muted);
  font-size:13px;
}

.hint {
  font-size:12px;
  color:var(--muted);
  margin-top:3px;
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
    <a class="nav-icon" href="/config" title="Config" data-minrole="operator">
      <img src="assets/config_24.svg" alt="Config" width="24" height="24"/>
    </a>
    <a class="nav-icon active" href="/users" title="Users" data-minrole="administrator">
      <img src="assets/user-badge-gear_24.svg" alt="Users" width="24" height="24"/>
    </a>
  </aside>

  <main class="main">
    <div class="header-row">
      <span class="title">PT Cluster Tumblers</span>
      <span class="header-user" id="header-user"></span>
    </div>

    <div class="content">
      <section class="panel">
        <div class="panel-header">
          Users
          <button class="add-btn" id="add-btn">Add User</button>
        </div>
        <div class="panel-body" id="user-list">
          <div class="empty">Loading…</div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-header" id="edit-title">User Settings</div>
        <div class="panel-body">
          <div id="edit-empty" class="empty">Select a user to edit</div>
          <div id="edit-form" style="display:none">
            <div class="form-wrap">
              <div class="field">
                <label for="f-username">Username</label>
                <input id="f-username" type="text" readonly/>
              </div>
              <div class="field">
                <label for="f-password">Password</label>
                <input id="f-password" type="password" autocomplete="new-password" placeholder="Leave blank to keep unchanged"/>
                <div class="hint" id="password-hint">Leave blank to keep current password</div>
              </div>
              <div class="field">
                <label for="f-role">Role</label>
                <select id="f-role">
                  <option value="administrator">administrator</option>
                  <option value="operator">operator</option>
                  <option value="viewer">viewer</option>
                </select>
              </div>
              <div class="form-actions">
                <button class="action-btn" id="save-btn">Save</button>
                <button class="cancel-btn" id="cancel-btn">Cancel</button>
                <button class="delete-btn" id="delete-btn">Delete</button>
              </div>
              <div class="error-msg" id="error-msg"></div>
              <div class="ok-msg" id="ok-msg"></div>
            </div>
          </div>
        </div>
      </section>
    </div>
  </main>

</div>
<script>
var currentUser = '';
var selectedUsername = '';
var isNewUser = false;
var users = [];

var ROLE_ORDER = {viewer:1, operator:2, administrator:3};

function applyNavRole(role) {
  var level = ROLE_ORDER[role] || 0;
  document.querySelectorAll('.nav-icon[data-minrole]').forEach(function(el) {
    var min = ROLE_ORDER[el.dataset.minrole] || 0;
    el.style.display = level >= min ? '' : 'none';
  });
}

// SSE для заголовка (имя текущего пользователя + logout) и роли навигации
(function() {
  var es = new EventSource('/api/v1/stream');
  es.onmessage = function(e) {
    try {
      var s = JSON.parse(e.data);
      currentUser = s.current_user || '';
      applyNavRole(s.current_role || '');
      renderHeader();
      refreshDeleteBtn();
    } catch(_) {}
  };
})();

function renderHeader() {
  var el = document.getElementById('header-user');
  if (!currentUser) { el.innerHTML = ''; return; }
  el.innerHTML =
    '<span>' + esc(currentUser) + '</span>' +
    '<button class="logout-btn" onclick="logout()">Logout</button>';
}

function logout() {
  fetch('/api/v1/logout', {method:'POST'}).then(function() {
    window.location.href = '/login';
  });
}

function esc(s) {
  return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
}

function loadUsers() {
  fetch('/api/v1/users').then(function(r) { return r.json(); }).then(function(data) {
    users = data || [];
    renderList();
  }).catch(function() {
    document.getElementById('user-list').innerHTML = '<div class="empty">Failed to load users</div>';
  });
}

function renderList() {
  var el = document.getElementById('user-list');
  if (!users.length) {
    el.innerHTML = '<div class="empty">No users</div>';
    return;
  }
  var html = '';
  users.forEach(function(u) {
    var cls = 'user-item' + (u.username === selectedUsername ? ' selected' : '');
    html += '<div class="' + cls + '" data-u="' + esc(u.username) + '" onclick="selectUser(this.dataset.u)">' +
      '<div class="user-item-name">' + esc(u.username) + '</div>' +
      '<div class="user-item-role">' + esc(u.role) + '</div>' +
      '</div>';
  });
  el.innerHTML = html;
}

function selectUser(username) {
  isNewUser = false;
  selectedUsername = username;
  renderList();

  var u = users.find(function(x) { return x.username === username; });
  if (!u) return;

  document.getElementById('edit-empty').style.display = 'none';
  document.getElementById('edit-form').style.display = '';
  document.getElementById('edit-title').textContent = 'User Settings';
  document.getElementById('f-username').value = u.username;
  document.getElementById('f-username').readOnly = true;
  document.getElementById('f-password').value = '';
  document.getElementById('password-hint').style.display = '';
  var roleEl = document.getElementById('f-role');
  roleEl.value = u.role;
  // Роль administrator не может быть изменена
  roleEl.disabled = (u.role === 'administrator');
  clearMessages();
  refreshDeleteBtn();
}

function refreshDeleteBtn() {
  var btn = document.getElementById('delete-btn');
  if (!btn) return;
  var isSelf = currentUser && selectedUsername &&
    currentUser.toLowerCase() === selectedUsername.toLowerCase();
  var isLast = users.length <= 1;
  btn.disabled = isNewUser || isSelf || isLast;
  btn.title = isSelf ? 'Cannot delete yourself' :
              isLast ? 'Cannot delete the last user' : '';
}

function addUser() {
  isNewUser = true;
  selectedUsername = '';
  renderList();

  document.getElementById('edit-empty').style.display = 'none';
  document.getElementById('edit-form').style.display = '';
  document.getElementById('edit-title').textContent = 'New User';
  document.getElementById('f-username').value = '';
  document.getElementById('f-username').readOnly = false;
  document.getElementById('f-password').value = '';
  document.getElementById('password-hint').style.display = 'none';
  var roleEl = document.getElementById('f-role');
  roleEl.value = 'operator';
  roleEl.disabled = false;
  clearMessages();
  refreshDeleteBtn();
  document.getElementById('f-username').focus();
}

function cancelEdit() {
  if (isNewUser) {
    isNewUser = false;
    selectedUsername = '';
    renderList();
    document.getElementById('edit-empty').style.display = '';
    document.getElementById('edit-form').style.display = 'none';
    document.getElementById('edit-title').textContent = 'User Settings';
  } else {
    // перечитываем текущее состояние
    selectUser(selectedUsername);
  }
}

function clearMessages() {
  document.getElementById('error-msg').style.display = 'none';
  document.getElementById('ok-msg').style.display = 'none';
}

function showError(msg) {
  var el = document.getElementById('error-msg');
  el.textContent = msg;
  el.style.display = 'block';
  document.getElementById('ok-msg').style.display = 'none';
}

function showOK(msg) {
  var el = document.getElementById('ok-msg');
  el.textContent = msg;
  el.style.display = 'block';
  document.getElementById('error-msg').style.display = 'none';
}

function saveUser() {
  clearMessages();
  var username = document.getElementById('f-username').value.trim();
  var password = document.getElementById('f-password').value;
  var role = document.getElementById('f-role').value;

  if (!username) { showError('Username is required'); return; }
  if (isNewUser && !password) { showError('Password is required for new user'); return; }

  var saveBtn = document.getElementById('save-btn');
  saveBtn.disabled = true;

  var body = {type: 'update_user', target_username: username};
  if (password) body.new_password = password;
  // Отправляем роль только если селектор активен (не заблокирован)
  var roleEl = document.getElementById('f-role');
  if (!roleEl.disabled) body.new_role = role;

  fetch('/api/v1/commands', {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify(body)
  }).then(function(r) {
    return r.json().then(function(d) { return {ok: r.ok, data: d}; });
  }).then(function(res) {
    saveBtn.disabled = false;
    if (res.ok) {
      if (res.data.redirect) {
        window.location.href = res.data.redirect;
        return;
      }
      showOK('Saved');
      var wasNew = isNewUser;
      isNewUser = false;
      selectedUsername = username;
      loadUsers();
      if (!wasNew) {
        setTimeout(function() { clearMessages(); }, 3000);
      }
    } else {
      showError(res.data.error || 'Save failed');
    }
  }).catch(function() {
    saveBtn.disabled = false;
    showError('Connection error');
  });
}

function deleteUser() {
  if (!selectedUsername) return;
  if (!confirm('Delete user "' + selectedUsername + '"?')) return;

  clearMessages();
  var delBtn = document.getElementById('delete-btn');
  delBtn.disabled = true;

  fetch('/api/v1/commands', {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({type: 'delete_user', target_username: selectedUsername})
  }).then(function(r) {
    return r.json().then(function(d) { return {ok: r.ok, data: d}; });
  }).then(function(res) {
    if (res.ok) {
      selectedUsername = '';
      isNewUser = false;
      document.getElementById('edit-empty').style.display = '';
      document.getElementById('edit-form').style.display = 'none';
      document.getElementById('edit-title').textContent = 'User Settings';
      loadUsers();
    } else {
      delBtn.disabled = false;
      showError(res.data.error || 'Delete failed');
    }
  }).catch(function() {
    delBtn.disabled = false;
    showError('Connection error');
  });
}

document.getElementById('add-btn').addEventListener('click', addUser);
document.getElementById('save-btn').addEventListener('click', saveUser);
document.getElementById('cancel-btn').addEventListener('click', cancelEdit);
document.getElementById('delete-btn').addEventListener('click', deleteUser);

loadUsers();
</script>
</body>
</html>
`
