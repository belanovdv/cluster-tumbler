package web

import "net/http"

func LoginHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(loginPageHTML))
	}
}

const loginPageHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>PT Cluster Tumblers - Login</title>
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

.main {
  padding:30px;
  display:flex;
  flex-direction:column;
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

.login-center {
  flex:1;
  display:flex;
  align-items:center;
  justify-content:center;
}

.card {
  background:var(--bg);
  border:1px solid var(--line);
  border-radius:12px;
  padding:40px 40px 36px;
  width:360px;
  box-shadow:0 2px 16px rgba(0,0,0,.06);
}

h1 {
  font-size:20px;
  font-weight:700;
  margin-bottom:24px;
}

label {
  display:block;
  font-size:13px;
  font-weight:500;
  color:var(--muted);
  margin-bottom:5px;
}

input {
  width:100%;
  padding:9px 12px;
  border:1px solid var(--line);
  border-radius:7px;
  font-size:15px;
  color:var(--text);
  background:var(--bg);
  outline:none;
  font-family:inherit;
}

.field { margin-bottom:18px; }

.form-footer {
  display:flex;
  justify-content:flex-end;
  margin-top:4px;
}

.login-btn {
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

.login-btn:hover { background:#4a4e64; border-color:#4a4e64; }
.login-btn:disabled { opacity:0.35; cursor:default; }

.error {
  display:none;
  background:var(--error-bg);
  color:var(--error-text);
  border-radius:7px;
  padding:10px 12px;
  font-size:13px;
  margin-top:16px;
}
</style>
</head>

<body>
<div class="layout">

  <aside class="rail">
    <div class="logo" title="PT">
      <img src="/assets/brand-icon.svg" alt="PT"/>
    </div>
  </aside>

  <main class="main">
    <div class="header-row">
      <span class="title">PT Cluster Tumblers</span>
    </div>

    <div class="login-center">
      <div class="card">
        <h1>Login</h1>
        <div class="field">
          <label for="username">Username</label>
          <input id="username" type="text" autocomplete="username"/>
        </div>
        <div class="field">
          <label for="password">Password</label>
          <input id="password" type="password" autocomplete="current-password"/>
        </div>
        <div class="form-footer">
          <button class="login-btn" id="login-btn">Login</button>
        </div>
        <div class="error" id="error-msg"></div>
      </div>
    </div>
  </main>

</div>
<script>
async function login() {
  var btn = document.getElementById('login-btn');
  var errEl = document.getElementById('error-msg');
  var username = document.getElementById('username').value;
  var password = document.getElementById('password').value;

  errEl.style.display = 'none';
  btn.disabled = true;

  try {
    var resp = await fetch('/api/v1/login', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({username: username, password: password}),
    });

    if (resp.ok) {
      window.location.href = '/';
    } else {
      var data = await resp.json().catch(function() { return {}; });
      errEl.textContent = data.error || 'Authentication error';
      errEl.style.display = 'block';
      btn.disabled = false;
    }
  } catch (e) {
    errEl.textContent = 'Connection error';
    errEl.style.display = 'block';
    btn.disabled = false;
  }
}

document.getElementById('login-btn').addEventListener('click', login);
document.getElementById('username').addEventListener('keydown', function(e) {
  if (e.key === 'Enter') document.getElementById('password').focus();
});
document.getElementById('password').addEventListener('keydown', function(e) {
  if (e.key === 'Enter') login();
});
document.getElementById('username').focus();
</script>
</body>
</html>
`
