(function () {
  'use strict';

  const $ = (sel, root) => (root || document).querySelector(sel);
  const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
  const byId = (id) => document.getElementById(id);

  const TOKEN_KEY = 'pideck_token';
  const USER_KEY = 'pideck_user';

  const ROUTES = ['painel', 'docker', 'tunnel', 'terminal', 'metricas', 'ficheiros', 'definicoes'];

  const state = {
    route: 'painel',
    username: '',
    metrics: null,
    docker: null,
    processes: null,
    system: null,
    tunnel: null,
    tunnelMode: 'quick',
    tunnelFormInit: false,
    tunnelPendingContainer: null,
    tunnelPendingPort: null,
    tunnelActionError: '',
    removeTarget: null,
    dockerFilter: 'all',
    dockerSearch: '',
    project: null,
    projectError: '',
    projectBusy: false,
    projectLoaded: false,
    filePath: '',
    files: [],
    fileFilter: '',
    fileRootEntries: [],
    filesLoaded: false,
    term: null,
    termBusy: false
  };

  let metricsTimer = null;
  let metricsBusy = false;
  let dockerBusy = false;
  let processesBusy = false;
  let tunnelBusy = false;
  let pollTick = 0;

  // -------------------------------------------------------------------------
  // Utilities
  // -------------------------------------------------------------------------

  function escapeHtml(value) {
    return String(value == null ? '' : value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function clampPct(v) {
    const n = Number(v);
    if (!isFinite(n)) return 0;
    return Math.max(0, Math.min(100, n));
  }

  function setText(id, text) {
    const el = byId(id);
    if (el) el.textContent = text;
  }

  function fmtPct(v) {
    return (Number(v) || 0).toFixed(1) + '%';
  }

  function fmtMB(v) {
    return Math.round(Number(v) || 0) + ' MB';
  }

  function fmtMem(mb) {
    const n = Number(mb) || 0;
    if (n >= 1024) return (n / 1024).toFixed(2) + ' GB';
    return Math.round(n) + ' MB';
  }

  function fmtGB(v) {
    return (Number(v) || 0).toFixed(1) + ' GB';
  }

  function fmtBytes(bytesPerSec) {
    const b = Number(bytesPerSec) || 0;
    if (b < 1024) return Math.round(b) + ' B/s';
    if (b < 1024 * 1024) return (b / 1024).toFixed(1) + ' KB/s';
    if (b < 1024 * 1024 * 1024) return (b / (1024 * 1024)).toFixed(1) + ' MB/s';
    return (b / (1024 * 1024 * 1024)).toFixed(2) + ' GB/s';
  }

  function fmtSize(bytes) {
    const b = Number(bytes) || 0;
    if (b < 1024) return b + ' B';
    if (b < 1024 * 1024) return (b / 1024).toFixed(1) + ' KB';
    if (b < 1024 * 1024 * 1024) return (b / (1024 * 1024)).toFixed(1) + ' MB';
    return (b / (1024 * 1024 * 1024)).toFixed(2) + ' GB';
  }

  function fmtUptime(seconds) {
    const s = Number(seconds);
    if (!isFinite(s) || s < 0) return '—';
    const totalMin = Math.floor(s / 60);
    const days = Math.floor(totalMin / 1440);
    const hours = Math.floor((totalMin % 1440) / 60);
    const mins = totalMin % 60;
    if (days > 0) return days + 'd ' + hours + 'h';
    if (hours > 0) return hours + 'h ' + mins + 'm';
    return mins + 'm';
  }

  function fmtClock(ms) {
    if (!ms) return '—';
    const d = new Date(ms);
    return d.toLocaleTimeString('pt-PT');
  }

  function fmtDateTime(ms) {
    if (!ms) return '—';
    const d = new Date(ms);
    try {
      return d.toLocaleString('pt-PT', { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' });
    } catch (_) {
      return d.toLocaleString();
    }
  }

  // -------------------------------------------------------------------------
  // Auth token storage
  // -------------------------------------------------------------------------

  function getToken() {
    return localStorage.getItem(TOKEN_KEY) || sessionStorage.getItem(TOKEN_KEY) || '';
  }

  function getStoredUser() {
    return localStorage.getItem(USER_KEY) || sessionStorage.getItem(USER_KEY) || '';
  }

  function setSession(token, username, remember) {
    clearToken();
    const store = remember ? localStorage : sessionStorage;
    store.setItem(TOKEN_KEY, token);
    store.setItem(USER_KEY, username || '');
    state.username = username || '';
  }

  function clearToken() {
    localStorage.removeItem(TOKEN_KEY);
    sessionStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(USER_KEY);
    sessionStorage.removeItem(USER_KEY);
  }

  // -------------------------------------------------------------------------
  // API helper
  // -------------------------------------------------------------------------

  async function api(path, opts) {
    opts = opts || {};
    const headers = Object.assign({}, opts.headers || {});
    const token = getToken();
    if (token) headers['Authorization'] = 'Bearer ' + token;
    let body = opts.body;
    if (body && typeof body !== 'string') {
      headers['Content-Type'] = 'application/json';
      body = JSON.stringify(body);
    }
    const resp = await fetch(path, { method: opts.method || 'GET', headers, body });
    if (resp.status === 401) {
      logout('Sessão expirada. Inicie sessão novamente.');
      throw new Error('Sessão expirada');
    }
    let data = null;
    try { data = await resp.json(); } catch (_) { /* ignore */ }
    if (!resp.ok) {
      throw new Error((data && data.message) || ('Erro HTTP ' + resp.status));
    }
    return data;
  }

  // -------------------------------------------------------------------------
  // Login / logout
  // -------------------------------------------------------------------------

  const loginView = byId('loginView');
  const appView = byId('appView');
  const loginForm = byId('loginForm');
  const loginFeedback = byId('loginFeedback');
  const usernameInput = byId('username');
  const passwordInput = byId('password');
  const togglePassword = byId('togglePassword');
  const togglePasswordIcon = byId('togglePasswordIcon');
  const logoutBtn = byId('logoutBtn');
  const sidebar = byId('sidebar');
  const sidebarBackdrop = byId('sidebarBackdrop');
  const menuBtn = byId('menuBtn');
  const navItems = $$('.nav-item[data-nav]');
  const views = $$('.view[data-view]');

  const loginHost = location.hostname || 'localhost';
  setText('loginBadgeHost', loginHost);
  setText('topTitle', loginHost);
  setText('brandSub', 'v1.0');

  function showLogin(message, isError) {
    appView.hidden = true;
    loginView.hidden = false;
    stopPolling();
    if (message) {
      loginFeedback.hidden = false;
      loginFeedback.textContent = message;
      loginFeedback.classList.toggle('error', !!isError);
    } else {
      loginFeedback.hidden = true;
      loginFeedback.textContent = '';
      loginFeedback.classList.remove('error');
    }
  }

  function showApp() {
    loginView.hidden = true;
    appView.hidden = false;
    loginFeedback.hidden = true;
    state.username = state.username || getStoredUser() || 'admin';
    applyRoute();
    loadSystemInfo();
    startPolling();
  }

  function logout(message) {
    clearToken();
    stopPolling();
    state.metrics = null;
    state.docker = null;
    state.processes = null;
    state.system = null;
    state.tunnel = null;
    state.tunnelFormInit = false;
    state.tunnelPendingContainer = null;
    state.tunnelPendingPort = null;
    state.tunnelActionError = '';
    state.removeTarget = null;
    state.project = null;
    state.projectError = '';
    state.projectLoaded = false;
    state.filesLoaded = false;
    const navTunnelBadge = byId('navTunnelBadge');
    if (navTunnelBadge) navTunnelBadge.hidden = true;
    showLogin(message || '', !!message);
  }

  loginForm.addEventListener('submit', async function (e) {
    e.preventDefault();
    const username = usernameInput.value.trim();
    const password = passwordInput.value;

    if (!username || !password) {
      loginFeedback.hidden = false;
      loginFeedback.classList.add('error');
      loginFeedback.textContent = 'Introduza utilizador e palavra-passe.';
      return;
    }

    loginFeedback.hidden = false;
    loginFeedback.classList.remove('error');
    loginFeedback.textContent = 'A validar credenciais...';

    try {
      const resp = await fetch('/api/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username: username, password: password })
      });
      if (!resp.ok) {
        let msg = 'Credenciais inválidas.';
        try {
          const data = await resp.json();
          if (data && data.message) msg = data.message;
        } catch (_) { /* ignore */ }
        loginFeedback.classList.add('error');
        loginFeedback.textContent = msg;
        return;
      }
      const data = await resp.json();
      if (!data.token) throw new Error('token missing');
      setSession(data.token, username, byId('rememberMe').checked);
      loginFeedback.classList.remove('error');
      loginFeedback.textContent = 'Sessão validada. A carregar painel...';
      setTimeout(showApp, 200);
    } catch (err) {
      loginFeedback.classList.add('error');
      loginFeedback.textContent = 'Erro de ligação ao servidor.';
    }
  });

  togglePassword.addEventListener('click', function () {
    const isPassword = passwordInput.type === 'password';
    passwordInput.type = isPassword ? 'text' : 'password';
    togglePasswordIcon.setAttribute('href', isPassword ? '#icon-eye-off' : '#icon-eye');
    togglePassword.setAttribute('aria-label', isPassword ? 'Ocultar palavra-passe' : 'Mostrar palavra-passe');
  });

  logoutBtn.addEventListener('click', function () { logout(); });

  // -------------------------------------------------------------------------
  // Sidebar / routing / polling
  // -------------------------------------------------------------------------

  function closeSidebar() {
    sidebar.classList.remove('open');
    sidebarBackdrop.hidden = true;
  }

  menuBtn.addEventListener('click', function () {
    if (sidebar.classList.contains('open')) {
      closeSidebar();
    } else {
      sidebar.classList.add('open');
      sidebarBackdrop.hidden = false;
    }
  });
  sidebarBackdrop.addEventListener('click', closeSidebar);

  function applyRoute() {
    let route = (location.hash || '#painel').replace(/^#/, '');
    if (route === 'websites') route = 'docker';
    if (ROUTES.indexOf(route) === -1) route = 'painel';
    state.route = route;

    views.forEach(function (v) {
      v.hidden = v.dataset.view !== route;
    });
    navItems.forEach(function (a) {
      const active = a.dataset.nav === route;
      a.classList.toggle('active', active);
      if (active) a.setAttribute('aria-current', 'page');
      else a.removeAttribute('aria-current');
    });

    closeSidebar();

    if (appView.hidden) return;

    if (route === 'painel' || route === 'docker' || route === 'tunnel') refreshDocker();
    if (route === 'docker') ensureProjectLoaded();
    if (route === 'tunnel') refreshTunnel();
    if (route === 'metricas') refreshProcesses();
    if (route === 'ficheiros' && !state.filesLoaded) loadFiles(state.filePath || '');
    if (route === 'definicoes') renderSettings();
    if (route === 'terminal' && state.metrics) initTerminal(state.metrics);
    if (state.metrics) renderMetrics(state.metrics);
  }

  window.addEventListener('hashchange', applyRoute);

  function stopPolling() {
    if (metricsTimer) {
      clearInterval(metricsTimer);
      metricsTimer = null;
    }
  }

  function startPolling() {
    stopPolling();
    pollTick = 0;
    refreshMetrics();
    refreshTunnel();
    if (state.route === 'painel' || state.route === 'docker' || state.route === 'tunnel') refreshDocker();
    if (state.route === 'metricas') refreshProcesses();
    metricsTimer = setInterval(function () {
      pollTick++;
      refreshMetrics();
      if ((state.route === 'painel' || state.route === 'docker' || state.route === 'tunnel') && pollTick % 2 === 0) {
        refreshDocker();
      }
      if (state.route === 'tunnel') {
        refreshTunnel();
      } else if (pollTick % 2 === 0) {
        refreshTunnel();
      }
      if (state.route === 'metricas') refreshProcesses();
    }, 5000);
  }

  async function refreshMetrics() {
    if (metricsBusy || !getToken()) return;
    metricsBusy = true;
    try {
      const m = await api('/api/metrics');
      renderMetrics(m);
    } catch (err) {
      if (getToken()) setOnlineStatus(false, null);
    } finally {
      metricsBusy = false;
    }
  }

  async function refreshDocker() {
    if (dockerBusy || !getToken()) return;
    dockerBusy = true;
    try {
      const snap = await api('/api/docker');
      renderDocker(snap);
    } catch (err) {
      renderDocker({
        available: false, daemon_running: false, error: err.message,
        containers: [], volumes: [], networks: [], running: 0, total: 0,
        images: 0, mem_used_mb: 0, cpu_pct: 0
      });
    } finally {
      dockerBusy = false;
    }
  }

  async function refreshProcesses() {
    if (processesBusy || !getToken()) return;
    processesBusy = true;
    try {
      const data = await api('/api/processes');
      renderProcesses(data.processes || []);
    } catch (err) {
      renderProcesses([]);
    } finally {
      processesBusy = false;
    }
  }

  async function loadSystemInfo() {
    try {
      state.system = await api('/api/system');
      renderSettings();
    } catch (_) { /* ignore */ }
  }

  function setOnlineStatus(online, m) {
    const status = byId('sidebarStatus');
    if (status) {
      status.classList.toggle('offline', !online);
      status.innerHTML = '<span class="online-dot"></span>' + (online ? 'ONLINE' : 'OFFLINE');
    }
    const topStatus = byId('topStatus');
    if (topStatus) {
      const badge = topStatus.closest('.badge');
      if (badge) badge.className = 'badge badge-lg ' + (online ? 'badge-success' : 'badge-stopped');
      if (online && m) topStatus.textContent = 'Ligado (' + (m.local_ip || m.hostname || 'local') + ')';
      else topStatus.textContent = online ? 'Ligado' : 'Offline';
    }
  }

  // -------------------------------------------------------------------------
  // Metrics rendering
  // -------------------------------------------------------------------------

  function forwardFill(values) {
    let last = null;
    for (let i = 0; i < values.length; i++) {
      if (typeof values[i] === 'number') last = values[i];
    }
    if (last === null) return null;
    let prev = null;
    return values.map(function (v) {
      if (typeof v === 'number') { prev = v; return v; }
      return prev === null ? null : prev;
    });
  }

  function renderLineChart(el, series) {
    if (!el) return;
    const clean = series.filter(function (s) { return s.values && s.values.length > 0; });
    if (!clean.length) {
      el.innerHTML = '<div class="chart-empty">A recolher amostras…</div>';
      return;
    }
    const n = Math.max.apply(null, clean.map(function (s) { return s.values.length; }));
    const top = 15, bottom = 125;
    const y = function (v) {
      const pct = clampPct(v) / 100;
      return (bottom - pct * (bottom - top)).toFixed(1);
    };
    let paths = '';
    clean.forEach(function (s) {
      const vals = s.values;
      let points = '';
      if (n <= 1) {
        const v = vals[vals.length - 1];
        points = '0,' + y(v) + ' 480,' + y(v);
      } else {
        const count = vals.length;
        points = vals.map(function (v, i) {
          const x = count <= 1 ? 0 : (i * 480 / (count - 1));
          return x.toFixed(1) + ',' + y(v);
        }).join(' ');
      }
      paths += '<polyline points="' + points + '" fill="none" stroke="' + s.color + '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"></polyline>';
    });
    const label = clean.map(function (s) { return s.label; }).join(', ');
    el.innerHTML = '<svg viewBox="0 0 480 140" preserveAspectRatio="none" role="img" aria-label="' + escapeHtml(label) + '">' +
      '<line x1="0" y1="20" x2="480" y2="20" stroke="#21262d" stroke-width="1"></line>' +
      '<line x1="0" y1="55" x2="480" y2="55" stroke="#21262d" stroke-width="1"></line>' +
      '<line x1="0" y1="90" x2="480" y2="90" stroke="#21262d" stroke-width="1"></line>' +
      '<line x1="0" y1="125" x2="480" y2="125" stroke="#30363d" stroke-width="1"></line>' +
      paths + '</svg>';
  }

  function renderNetBars(el, history) {
    if (!el) return;
    const recent = (history || []).slice(-24);
    if (recent.length < 2) {
      el.innerHTML = '<div class="chart-empty">A recolher amostras…</div>';
      return;
    }
    let maxVal = 1;
    recent.forEach(function (s) {
      maxVal = Math.max(maxVal, Number(s.rx) || 0, Number(s.tx) || 0);
    });
    el.innerHTML = recent.map(function (s) {
      const rxH = Math.max(2, Math.round((Number(s.rx) || 0) / maxVal * 100));
      const txH = Math.max(2, Math.round((Number(s.tx) || 0) / maxVal * 100));
      return '<div class="bar-group">' +
        '<div class="bar-download" style="height:' + rxH + '%" title="Download: ' + escapeHtml(fmtBytes(s.rx)) + '"></div>' +
        '<div class="bar-upload" style="height:' + txH + '%" title="Upload: ' + escapeHtml(fmtBytes(s.tx)) + '"></div>' +
        '</div>';
    }).join('');
  }

  function renderMetrics(m) {
    state.metrics = m;
    const history = Array.isArray(m.history) ? m.history : [];
    const hostname = m.hostname || 'localhost';
    const net = m.network || {};
    const disk = m.disk || {};
    const user = state.username || 'admin';

    // Header / sidebar
    setText('topTitle', m.os === 'windows' ? hostname : hostname);
    setText('brandSub', 'v1.0 • ' + hostname);
    setText('sidebarUser', user + '@' + hostname);
    setText('sidebarIp', m.local_ip || net.ip || '—');
    setText('sidebarUptime', 'Uptime: ' + fmtUptime(m.uptime_sec));
    setText('topSub', (m.cpu_model || m.os_name || m.os || 'Sistema') + ' • ' + (m.num_cpu || 0) + ' núcleos lógicos • ' + fmtGB((Number(m.memory_total_mb) || 0) / 1024) + ' RAM');
    setOnlineStatus(true, m);

    // ---- Painel: Rede e Ligação ----
    const netLabel = (net.interface || 'Rede') + ' • ligado';
    setText('netBadgeText', netLabel);
    setText('localIp', net.ip || '—');
    setText('localPrefix', '/' + (net.prefix || 0) + ' • ' + (net.interface || '—'));
    setText('publicIp', m.public_ip || '—');
    setText('netInterface', net.interface || '—');
    setText('netGateway', net.gateway || '—');
    setText('netDns', (net.dns && net.dns.length) ? net.dns.join(', ') : '—');
    setText('netMac', net.mac || '—');
    setText('netDescription', net.description || '—');

    // ---- Painel: Hardware ----
    const hardware = [m.os_name || m.os, m.arch ? String(m.arch).toUpperCase() : ''].filter(Boolean).join(' • ');
    setText('hardwareEnv', hardware || '—');

    const temp = (typeof m.temperature_c === 'number') ? m.temperature_c : null;
    setText('tempValuePainel', temp === null ? 'N/D' : temp.toFixed(1) + '°C');
    const tempBadge = byId('tempStatusBadge');
    if (tempBadge) {
      if (temp === null) {
        tempBadge.textContent = 'N/D';
        tempBadge.className = 'badge badge-stopped';
      } else if (temp >= 70) {
        tempBadge.textContent = 'Alerta';
        tempBadge.className = 'badge badge-warning';
      } else {
        tempBadge.textContent = 'Normal';
        tempBadge.className = 'badge badge-success';
      }
      tempBadge.style.padding = '2px 6px';
    }

    const cpuPct = clampPct(m.cpu_pct);
    setText('cpuCoresLabel', (m.num_cpu || 0) + ' núcleos lógicos');
    setText('cpuLoadValue', fmtPct(m.cpu_pct));
    const cpuBar = byId('cpuBarFill');
    if (cpuBar) cpuBar.style.width = cpuPct.toFixed(1) + '%';

    const memTotal = Number(m.memory_total_mb) || 0;
    const memUsed = Number(m.memory_used_mb) || 0;
    const memPct = memTotal > 0 ? clampPct(memUsed / memTotal * 100) : 0;
    setText('memPercentLabel', memPct.toFixed(1) + '%');
    setText('memValueLabel', Math.round(memUsed) + ' MB / ' + Math.round(memTotal) + ' MB');
    const memBar = byId('memBarFill');
    if (memBar) {
      memBar.style.width = memPct.toFixed(1) + '%';
      memBar.className = 'bar-fill ' + (memPct >= 85 ? 'warning' : 'primary');
    }

    const diskTotal = Number(disk.total_gb) || 0;
    const diskUsed = Number(disk.used_gb) || 0;
    const diskPct = diskTotal > 0 ? clampPct(diskUsed / diskTotal * 100) : 0;
    setText('diskLabelPainel', 'Armazenamento (' + (disk.mount || 'disco') + ')');
    setText('diskPercentLabel', diskTotal > 0 ? diskPct.toFixed(1) + '%' : '—');
    setText('diskValuePainel', diskTotal > 0 ? fmtGB(diskUsed) + ' / ' + fmtGB(diskTotal) : '—');
    const diskBar = byId('diskBarFill');
    if (diskBar) {
      diskBar.style.width = diskPct.toFixed(1) + '%';
      diskBar.className = 'bar-fill ' + (diskPct >= 85 ? 'warning' : 'success');
    }

    // ---- Painel: histórico CPU / RAM / Temp ----
    const cpuVals = history.map(function (s) { return Number(s.cpu) || 0; });
    const memVals = history.map(function (s) { return Number(s.mem) || 0; });
    const tempValsRaw = history.map(function (s) { return (typeof s.temp === 'number') ? s.temp : null; });
    const tempFilled = forwardFill(tempValsRaw);
    const series = [
      { values: cpuVals, color: '#58a6ff', label: 'CPU' },
      { values: memVals, color: '#3fb950', label: 'RAM' }
    ];
    if (tempFilled && tempFilled.some(function (v) { return v !== null; })) {
      series.push({ values: tempFilled.map(function (v) { return v === null ? 0 : v; }), color: '#e11d48', label: 'Temperatura' });
    }
    renderLineChart(byId('cpuChartPainel'), series);
    setText('legendCpuPainel', 'CPU (' + fmtPct(m.cpu_pct) + ')');
    setText('legendMemPainel', 'RAM (' + memPct.toFixed(1) + '%)');
    const tempWrap = byId('legendTempWrap');
    if (tempWrap) tempWrap.hidden = !(tempFilled && tempFilled.some(function (v) { return v !== null; }));
    if (tempFilled) setText('legendTempPainel', 'Temp (' + (temp === null ? 'N/D' : temp.toFixed(1) + '°C') + ')');
    if (history.length) {
      setText('chartStartPainel', fmtClock(history[0].t));
      setText('chartEndPainel', 'Agora (' + fmtClock(history[history.length - 1].t) + ')');
    } else {
      setText('chartStartPainel', '—');
      setText('chartEndPainel', 'Agora');
    }

    // ---- Painel: tráfego ----
    setText('rxRatePainel', fmtBytes(m.net_rx_bps));
    setText('txRatePainel', fmtBytes(m.net_tx_bps));
    setText('netChartSub', 'Débito em tempo real • ' + (net.interface || 'todas as interfaces'));
    renderNetBars(byId('netChartPainel'), history);
    if (history.length) setText('netChartStart', fmtClock(history[0].t));
    else setText('netChartStart', '—');

    // ---- Métricas ----
    setText('metricsCpuValue', fmtPct(m.cpu_pct));
    setText('metricsCpuSub', (m.num_cpu || 0) + ' núcleos lógicos' + (m.cpu_model ? ' • ' + m.cpu_model : ''));
    setText('metricsTempValue', temp === null ? 'N/D' : temp.toFixed(1) + '°C');
    setText('metricsTempSub', temp === null ? 'Sensor não disponível neste sistema' : 'Alerta acima de 70°C');
    setText('metricsMemValue', Math.round(memUsed) + ' / ' + Math.round(memTotal) + ' MB');
    setText('metricsSwapSub', 'Swap/Compromisso: ' + Math.round(Number(m.swap_used_mb) || 0) + ' / ' + Math.round(Number(m.swap_total_mb) || 0) + ' MB');
    setText('metricsDiskValue', diskTotal > 0 ? diskPct.toFixed(1) + '%' : '—');
    setText('metricsDiskSub', diskTotal > 0 ? fmtGB(diskUsed) + ' / ' + fmtGB(diskTotal) + ' — ' + (disk.label || disk.mount || 'disco') : 'Sem dados de disco');
    setText('metricsCoreSub', (m.cpu_model || 'Processador') + ' • ' + (m.num_cpu || 0) + ' núcleos lógicos');
    setText('metricsCoreAvg', 'Média: ' + fmtPct(m.cpu_pct));

    const cores = Array.isArray(m.cpu_per_core) ? m.cpu_per_core : [];
    const coresList = byId('coresList');
    if (coresList) {
      if (!cores.length) {
        coresList.innerHTML = '<div class="empty-state">Métricas por núcleo não disponíveis neste sistema.</div>';
      } else {
        coresList.innerHTML = cores.map(function (v, i) {
          return '<div class="core-row">' +
            '<div class="core-row-top"><span>Núcleo ' + i + '</span><span class="core-value">' + fmtPct(v) + '</span></div>' +
            '<div class="bar"><div class="bar-fill" style="width:' + clampPct(v).toFixed(1) + '%"></div></div>' +
            '</div>';
        }).join('');
      }
    }

    renderLineChart(byId('metricsChart'), series);
    setText('metricsChartBadge', history.length + (history.length === 1 ? ' amostra' : ' amostras'));
    let maxCpu = 0, maxMem = 0;
    history.forEach(function (s) {
      maxCpu = Math.max(maxCpu, Number(s.cpu) || 0);
      maxMem = Math.max(maxMem, Number(s.mem) || 0);
    });
    const tempFoot = temp === null ? '' : ' • Temp atual: ' + temp.toFixed(1) + '°C';
    setText('metricsChartFoot', history.length ? 'Pico CPU: ' + maxCpu.toFixed(1) + '% • Pico RAM: ' + maxMem.toFixed(1) + '%' + tempFoot : '—');
    if (history.length) setText('metricsChartEnd', 'Agora (' + fmtClock(history[history.length - 1].t) + ')');

    // ---- Files storage + Settings live values ----
    renderFileStorage(m);
    if (state.route === 'definicoes') renderSettings();
    if (state.processes) renderProcesses(state.processes);
    initTerminal(m);
    if (state.docker) renderDocker(state.docker);
  }

  // -------------------------------------------------------------------------
  // Docker rendering
  // -------------------------------------------------------------------------

  function containerStateBadge(c) {
    const s = String(c.state || '').toLowerCase();
    if (s === 'running') return '<span class="badge badge-success"><span class="dot"></span>A correr</span>';
    if (s === 'paused') return '<span class="badge badge-warning">Pausado</span>';
    if (s === 'restarting') return '<span class="badge badge-warning">A reiniciar</span>';
    return '<span class="badge badge-stopped"><span class="dot"></span>Parado</span>';
  }

  function containerActions(c) {
    const id = escapeHtml(c.id);
    const running = String(c.state || '').toLowerCase() === 'running';
    const cls = 'btn btn-secondary btn-xs';
    let html = '';
    if (running) {
      html += '<button class="' + cls + '" type="button" data-docker-action="stop" data-id="' + id + '">Parar</button>';
      html += '<button class="' + cls + '" type="button" data-docker-action="restart" data-id="' + id + '">Reiniciar</button>';
      if (!c.self) {
        html += '<button class="' + cls + '" type="button" data-docker-action="tunnel" data-id="' + id + '">Túnel</button>';
      }
    } else {
      html += '<button class="' + cls + '" type="button" data-docker-action="start" data-id="' + id + '">Iniciar</button>';
    }
    html += '<button class="' + cls + '" type="button" data-docker-action="logs" data-id="' + id + '">Logs</button>';
    if (c.self) {
      html += '<span class="badge badge-neutral" title="Contentor do próprio PiDeck — remoção bloqueada">Protegido</span>';
    } else {
      html += '<button class="btn btn-danger btn-xs" type="button" data-docker-action="remove" data-id="' + id + '">Remover</button>';
    }
    return html;
  }

  function containerNameCell(c, fallback) {
    const selfBadge = c.self ? ' <span class="badge badge-neutral" title="Contentor do próprio PiDeck">PiDeck</span>' : '';
    return '<div class="cell-stack"><div class="name-cell">' + escapeHtml(c.name || fallback) + selfBadge + '</div>' +
      '<div class="sub-line">' + escapeHtml(c.image || '—') + '</div></div>';
  }

  function overviewContainerRow(c) {
    const running = String(c.state || '').toLowerCase() === 'running';
    return '<tr>' +
      '<td data-label="Nome e Imagem">' + containerNameCell(c, String(c.id || '').slice(0, 12)) + '</td>' +
      '<td data-label="Estado">' + containerStateBadge(c) + '</td>' +
      '<td data-label="Portas" class="value-mono-sm muted">' + escapeHtml(c.ports || '—') + '</td>' +
      '<td data-label="Uptime" class="value-mono-sm muted">' + escapeHtml(c.status || '—') + '</td>' +
      '<td data-label="RAM" class="value-mono-sm">' + (running ? fmtMem(c.mem_mb) : '—') + '</td>' +
      '<td data-label="CPU" class="value-mono-sm">' + (running ? (Number(c.cpu_pct) || 0).toFixed(1) + '%' : '—') + '</td>' +
      '<td data-label="Ações"><div class="actions">' + containerActions(c) + '</div></td>' +
      '</tr>';
  }

  function dockerUnavailableReason(snap) {
    if (!snap.available) {
      return '<strong>Docker não encontrado.</strong> ' + escapeHtml(snap.error || 'A CLI do Docker não está instalada ou não está no PATH.');
    }
    if (!snap.daemon_running) {
      return escapeHtml(snap.error || 'O daemon do Docker não está em execução. Inicie o Docker e atualize.');
    }
    return '';
  }

  function renderDocker(snap) {
    state.docker = snap;
    const containers = Array.isArray(snap.containers) ? snap.containers : [];
    const running = Number(snap.running) || 0;
    const total = Number(snap.total) || containers.length;

    // Sidebar badge
    const navBadge = byId('navDockerBadge');
    if (navBadge) {
      if (snap.available && snap.daemon_running) {
        navBadge.hidden = false;
        navBadge.textContent = running + ' ativos';
      } else {
        navBadge.hidden = true;
      }
    }

    // Stat cards
    setText('dockerStatRunning', snap.daemon_running ? (running + ' / ' + total) : '—');
    setText('dockerStatRunningSub', snap.daemon_running ? ((total - running) + ' parado(s)') : (snap.available ? 'Docker parado' : 'Docker não instalado'));
    setText('dockerStatMem', snap.daemon_running ? fmtMem(snap.mem_used_mb) : '—');
    const memTotal = state.metrics ? Number(state.metrics.memory_total_mb) || 0 : 0;
    setText('dockerStatMemSub', snap.daemon_running
      ? (memTotal > 0 ? (Number(snap.mem_used_mb) / memTotal * 100).toFixed(1) + '% da RAM do sistema' : 'soma dos contentores')
      : '—');
    setText('dockerStatImages', snap.daemon_running ? String(Number(snap.images) || 0) : '—');
    setText('dockerStatState', !snap.available ? 'Indisponível' : (!snap.daemon_running ? 'Docker parado' : 'A correr'));
    setText('dockerStatStateSub', !snap.available
      ? 'CLI não encontrada'
      : (!snap.daemon_running ? 'Daemon não está em execução' : ('Docker ' + (snap.version || ''))));

    // Banner
    const banner = byId('dockerBanner');
    const reason = dockerUnavailableReason(snap);
    if (banner) {
      if (reason) {
        banner.innerHTML = reason;
        banner.hidden = false;
      } else {
        banner.hidden = true;
        banner.textContent = '';
      }
    }

    // Pills counts
    const stopped = Math.max(0, total - running);
    setText('dockerPillAll', 'Todos (' + total + ')');
    setText('dockerPillRunning', 'A correr (' + running + ')');
    setText('dockerPillStopped', 'Parados (' + stopped + ')');
    $$('.pill[data-docker-filter]').forEach(function (p) {
      p.classList.toggle('active', p.dataset.dockerFilter === state.dockerFilter);
    });

    // Overview table
    const overviewBody = byId('overviewContainers');
    setText('overviewDockerSummary', snap.daemon_running ? (running + ' a correr • ' + total + ' total') : (snap.available ? 'Docker parado' : 'Docker não encontrado'));
    if (overviewBody) {
      if (reason) {
        overviewBody.innerHTML = '<tr><td colspan="7" class="empty-cell">' + (snap.available ? 'O daemon do Docker não está em execução neste computador.' : 'Docker CLI não encontrado neste computador.') + '</td></tr>';
      } else if (!containers.length) {
        overviewBody.innerHTML = '<tr><td colspan="7" class="empty-cell">Não existem contentores Docker neste computador.</td></tr>';
      } else {
        overviewBody.innerHTML = containers.slice(0, 5).map(overviewContainerRow).join('');
      }
    }

    // Full table
    renderDockerTable(snap);

    // Networks
    const netsEl = byId('dockerNetworks');
    if (netsEl) {
      const nets = Array.isArray(snap.networks) ? snap.networks : [];
      if (!snap.daemon_running) {
        netsEl.innerHTML = '<div class="empty-state">Sem dados do Docker.</div>';
      } else if (!nets.length) {
        netsEl.innerHTML = '<div class="empty-state">Sem redes Docker.</div>';
      } else {
        netsEl.innerHTML = nets.map(function (n) {
          return '<div class="stack-item"><div><div class="stack-item-main">' + escapeHtml(n.name) + '</div>' +
            '<div class="stack-item-sub">driver: ' + escapeHtml(n.driver || '—') + ' • scope: ' + escapeHtml(n.scope || '—') + '</div></div>' +
            '<span class="value-mono-sm muted">' + escapeHtml(n.driver || '—') + '</span></div>';
        }).join('');
      }
    }

    // Volumes
    const volsEl = byId('dockerVolumes');
    if (volsEl) {
      const vols = Array.isArray(snap.volumes) ? snap.volumes : [];
      if (!snap.daemon_running) {
        volsEl.innerHTML = '<div class="empty-state">Sem dados do Docker.</div>';
      } else if (!vols.length) {
        volsEl.innerHTML = '<div class="empty-state">Sem volumes Docker.</div>';
      } else {
        volsEl.innerHTML = vols.map(function (v) {
          return '<div class="stack-item"><div style="min-width:0"><div class="stack-item-main">' + escapeHtml(v.name) + '</div>' +
            '<div class="stack-item-sub truncate">' + escapeHtml(v.mountpoint || '—') + '</div></div>' +
            '<span class="value-mono-sm muted">' + escapeHtml(v.driver || '—') + '</span></div>';
        }).join('');
      }
    }

    if (state.route === 'tunnel') syncTunnelContainerOptions();
  }

  function renderDockerTable(snap) {
    const body = byId('dockerTableBody');
    if (!body) return;
    const containers = Array.isArray(snap.containers) ? snap.containers : [];
    if (!snap.available || !snap.daemon_running) {
      body.innerHTML = '<tr><td colspan="6" class="empty-cell">' + (snap.available ? 'O daemon do Docker não está em execução. Inicie o Docker e atualize.' : 'Docker CLI não encontrado neste computador.') + '</td></tr>';
      return;
    }
    const q = state.dockerSearch.trim().toLowerCase();
    const filtered = containers.filter(function (c) {
      const running = String(c.state || '').toLowerCase() === 'running';
      if (state.dockerFilter === 'running' && !running) return false;
      if (state.dockerFilter === 'stopped' && running) return false;
      if (q) {
        const hay = ((c.name || '') + ' ' + (c.image || '') + ' ' + (c.ports || '')).toLowerCase();
        if (hay.indexOf(q) === -1) return false;
      }
      return true;
    });
    if (!filtered.length) {
      body.innerHTML = '<tr><td colspan="6" class="empty-cell">' + (containers.length ? 'Nenhum contentor corresponde ao filtro.' : 'Não existem contentores Docker neste computador.') + '</td></tr>';
      return;
    }
    body.innerHTML = filtered.map(function (c) {
      const isRunning = String(c.state || '').toLowerCase() === 'running';
      return '<tr>' +
        '<td data-label="Nome e Imagem">' + containerNameCell(c, String(c.id || '').slice(0, 12)) + '</td>' +
        '<td data-label="Estado">' + containerStateBadge(c) + '</td>' +
        '<td data-label="Portas" class="value-mono-sm muted">' + escapeHtml(c.ports || '—') + '</td>' +
        '<td data-label="Estado detalhado" class="value-mono-sm muted">' + escapeHtml(c.status || '—') + '</td>' +
        '<td data-label="RAM / CPU" class="value-mono-sm">' + (isRunning ? (fmtMem(c.mem_mb) + ' • ' + (Number(c.cpu_pct) || 0).toFixed(1) + '%') : '—') + '</td>' +
        '<td data-label="Ações"><div class="actions">' + containerActions(c) + '</div></td>' +
        '</tr>';
    }).join('');
  }

  async function handleDockerAction(action, id, btn) {
    if (!id) return;
    if (action === 'logs') {
      openLogs(id);
      return;
    }
    if (action === 'tunnel') {
      state.tunnelPendingContainer = id;
      if (location.hash === '#tunnel') applyRoute();
      else location.hash = '#tunnel';
      return;
    }
    const container = state.docker && Array.isArray(state.docker.containers)
      ? state.docker.containers.find(function (c) { return c.id === id; })
      : null;
    if (action === 'remove') {
      openRemoveDialog(id);
      return;
    }
    const label = container ? container.name : id.slice(0, 12);
    const selfWarn = container && container.self ? ' Este é o contentor do PiDeck: vais perder o acesso ao painel.' : '';
    const tunnelWarn = action === 'stop' ? ' O túnel Cloudflare (se ativo) não é desligado.' : '';
    if (action === 'stop' && !window.confirm('Parar o contentor "' + label + '"?' + selfWarn + tunnelWarn)) return;
    if (action === 'restart' && !window.confirm('Reiniciar o contentor "' + label + '"?' + selfWarn)) return;
    if (btn) {
      btn.disabled = true;
      btn.textContent = '...';
    }
    try {
      await api('/api/docker/action', { method: 'POST', body: { id: id, action: action } });
      await refreshDocker();
      if (state.project && state.project.path) inspectProject(state.project.path, true);
    } catch (err) {
      window.alert('Não foi possível executar a ação: ' + err.message);
      if (btn) {
        btn.disabled = false;
      }
      refreshDocker();
    }
  }

  // -------------------------------------------------------------------------
  // Docker projects (folder / compose / Dockerfile)
  // -------------------------------------------------------------------------

  const PROJECT_PATH_KEY = 'pideck_project_path';
  const DB_PORT_NAMES = {
    1433: 'SQL Server',
    1521: 'Oracle',
    3306: 'MySQL/MariaDB',
    5432: 'PostgreSQL',
    5433: 'PostgreSQL',
    5984: 'CouchDB',
    6379: 'Redis',
    9042: 'Cassandra',
    11211: 'Memcached',
    27017: 'MongoDB'
  };

  function savedProjectPath() {
    try { return (localStorage.getItem(PROJECT_PATH_KEY) || '').trim(); } catch (_) { return ''; }
  }

  function saveProjectPath(path) {
    try {
      if (path) localStorage.setItem(PROJECT_PATH_KEY, path);
      else localStorage.removeItem(PROJECT_PATH_KEY);
    } catch (_) { /* ignore */ }
  }

  function ensureProjectLoaded() {
    if (state.projectLoaded) return;
    state.projectLoaded = true;
    const input = byId('dockerProjectPath');
    const saved = savedProjectPath();
    if (input && saved && !input.value.trim()) input.value = saved;
    if (saved) inspectProject(saved, true);
  }

  function projectPathValue() {
    const input = byId('dockerProjectPath');
    return String(input ? input.value : '').trim() || (state.project && state.project.path) || '';
  }

  function projectKindLabel(kind) {
    if (kind === 'compose') return 'Docker Compose';
    if (kind === 'dockerfile') return 'Dockerfile';
    return 'Sem ficheiros Docker';
  }

  async function inspectProject(pathArg, silent) {
    if (state.projectBusy) return;
    const input = byId('dockerProjectPath');
    const path = String(pathArg != null ? pathArg : (input ? input.value : '')).trim();
    if (!path) {
      state.projectError = 'Indique a pasta do projeto Docker.';
      state.project = null;
      renderProject();
      return;
    }
    state.projectBusy = true;
    if (!silent) state.projectError = '';
    renderProject();
    try {
      const info = await api('/api/docker/projects/inspect', { method: 'POST', body: { path: path } });
      state.project = info;
      state.projectError = '';
      saveProjectPath(path);
      if (input) input.value = path;
    } catch (err) {
      state.project = null;
      state.projectError = err.message || 'Não foi possível analisar a pasta do projeto.';
    } finally {
      state.projectBusy = false;
      renderProject();
    }
  }

  async function runProjectUp() {
    if (state.projectBusy) return;
    const path = projectPathValue();
    if (!path) {
      state.projectError = 'Indique a pasta do projeto Docker.';
      renderProject();
      return;
    }
    state.projectBusy = true;
    state.projectError = '';
    renderProject();
    try {
      const info = await api('/api/docker/projects/up', { method: 'POST', body: { path: path } });
      state.project = info;
      state.projectError = '';
      saveProjectPath(path);
      await refreshDocker();
    } catch (err) {
      state.projectError = 'Não foi possível arrancar o projeto: ' + (err.message || 'erro desconhecido');
    } finally {
      state.projectBusy = false;
      renderProject();
    }
  }

  async function runProjectAction(action) {
    if (state.projectBusy) return;
    const path = projectPathValue();
    if (!path) {
      state.projectError = 'Indique a pasta do projeto Docker.';
      renderProject();
      return;
    }
    const name = (state.project && (state.project.name || state.project.path)) || path;
    if (action === 'stop' && !window.confirm('Parar os contentores do projeto "' + name + '"? Os túneis Cloudflare não são desligados (a exposição pública fica sem resposta até o projeto voltar a correr).')) return;
    if (action === 'restart' && !window.confirm('Reiniciar os contentores do projeto "' + name + '"? Os túneis Cloudflare mantêm-se ativos.')) return;
    if (action === 'down' && !window.confirm('Remover a stack "' + name + '" (docker compose down)? Os contentores e a rede do projeto são removidos; volumes nomeados não são apagados. Os túneis Cloudflare não são desligados automaticamente.')) return;
    state.projectBusy = true;
    state.projectError = '';
    renderProject();
    try {
      const info = await api('/api/docker/projects/action', { method: 'POST', body: { path: path, action: action } });
      state.project = info;
      state.projectError = '';
      await refreshDocker();
    } catch (err) {
      state.projectError = 'Não foi possível executar a ação no projeto: ' + (err.message || 'erro desconhecido');
    } finally {
      state.projectBusy = false;
      renderProject();
    }
  }

  function projectContainsSelf(info) {
    const containers = info && Array.isArray(info.containers) ? info.containers : [];
    return containers.some(function (c) { return !!c.self; });
  }

  function renderProject() {
    const el = byId('dockerProjectResult');
    const inspectBtn = byId('dockerProjectInspectBtn');
    const upBtn = byId('dockerProjectUpBtn');
    if (inspectBtn) inspectBtn.disabled = state.projectBusy;
    if (upBtn) upBtn.disabled = state.projectBusy;
    if (!el) return;
    const info = state.project;
    const haveError = !!state.projectError;
    if (!info && !haveError) {
      el.hidden = true;
      el.innerHTML = '';
      return;
    }
    el.hidden = false;
    let html = '';
    if (haveError) {
      html += '<div class="notice notice-danger"><strong>Erro:</strong> ' + escapeHtml(state.projectError) + '</div>';
    }
    if (!info) {
      el.innerHTML = html;
      return;
    }

    const kindLabel = projectKindLabel(info.kind);
    const files = [];
    if (Array.isArray(info.compose_files) && info.compose_files.length) {
      info.compose_files.forEach(function (f) { if (f) files.push(f); });
    } else if (info.compose_file) {
      files.push(info.compose_file);
    }
    if (info.dockerfile) files.push(info.dockerfile);
    const selfProject = projectContainsSelf(info);
    const busy = state.projectBusy ? ' disabled' : '';
    const containers = Array.isArray(info.containers) ? info.containers : [];
    const ports = Array.isArray(info.ports) ? info.ports : [];

    html += '<div class="project-summary">' +
      '<span class="project-summary-main">' + escapeHtml(info.name || info.path || 'projeto') + '</span>' +
      '<span class="badge ' + (info.kind === 'none' ? 'badge-neutral' : 'badge-success') + '">' + escapeHtml(kindLabel) + '</span>' +
      (files.length ? '<span class="value-mono-sm muted">' + escapeHtml(files.join(' • ')) + '</span>' : '') +
      (info.host_path ? '<span class="project-summary-path">Anfitrião: ' + escapeHtml(info.host_path) + '</span>' : '') +
      '</div>';

    if (info.error) {
      html += '<div class="notice notice-danger"><strong>Bloqueado:</strong> ' + escapeHtml(info.error) + '</div>';
    }
    if (info.warning) {
      html += '<div class="notice"><strong>Aviso:</strong> ' + escapeHtml(info.warning) + '</div>';
    }
    if (selfProject) {
      html += '<div class="notice notice-danger"><strong>Proteção do PiDeck:</strong> este projeto inclui o contentor do próprio PiDeck. As ações de pilha estão bloqueadas para evitar perder o acesso ao painel.</div>';
    }

    if (!info.error && info.kind !== 'none') {
      let actions = '<div class="project-actions">' +
        '<button class="btn btn-primary btn-sm" type="button" data-project-action="up"' + (busy || selfProject ? ' disabled' : '') + '>' + (info.kind === 'dockerfile' ? 'Construir e arrancar (Dockerfile)' : 'Arrancar projeto (up -d)') + '</button>';
      if (containers.length) {
        actions += '<button class="btn btn-secondary btn-sm" type="button" data-project-action="stop"' + (busy || selfProject ? ' disabled' : '') + '>Parar stack</button>' +
          '<button class="btn btn-secondary btn-sm" type="button" data-project-action="restart"' + (busy || selfProject ? ' disabled' : '') + '>Reiniciar stack</button>';
      }
      if (containers.length) {
        actions += '<button class="btn btn-danger btn-sm" type="button" data-project-action="down"' + (busy || selfProject ? ' disabled' : '') + '>Remover stack (down)</button>';
      }
      actions += '</div>';
      html += actions;
      if (containers.length) {
        html += '<div class="row row-wrap gap-2"><span class="label">Contentores:</span>' +
          containers.map(function (c) {
            return '<span class="row gap-2"><span class="name-cell">' + escapeHtml(c.name || String(c.id || '').slice(0, 12)) + '</span>' + containerStateBadge(c) + '</span>';
          }).join('') + '</div>';
      }
      if (ports.length) {
        html += '<div class="table-wrap"><table class="data-table"><thead><tr>' +
          '<th>Contentor</th><th>Porta publicada</th><th>Acesso local</th><th>Ações</th>' +
          '</tr></thead><tbody>' + ports.map(function (p) {
            const port = Number(p.host_port);
            const dbName = DB_PORT_NAMES[port];
            const shortId = String(p.container_id || '').slice(0, 12);
            let access = '<div class="project-port-links">';
            if (p.lan_url) {
              access += '<a class="project-port-link" href="' + escapeHtml(p.lan_url) + '" target="_blank" rel="noopener noreferrer">Abrir IP local (' + escapeHtml(p.lan_url.replace(/^https?:\/\//, '')) + ')</a>';
            } else if (p.local_url) {
              access += '<a class="project-port-link" href="' + escapeHtml(p.local_url) + '" target="_blank" rel="noopener noreferrer">Abrir local (' + escapeHtml(p.local_url.replace(/^https?:\/\//, '')) + ')</a>';
            }
            if (p.lan_url && p.local_url) {
              access += '<a class="project-port-link" href="' + escapeHtml(p.local_url) + '" target="_blank" rel="noopener noreferrer">' + escapeHtml(p.local_url.replace(/^https?:\/\//, '')) + '</a>';
            }
            access += '</div>' +
              '<div class="sub-line ' + (p.reachable ? 'project-port-reachable' : 'project-port-unreachable') + '">' +
              (p.reachable ? 'Acessível' : 'Sem resposta TCP') + '</div>';
            let portAction = '';
            if (dbName) {
              portAction = '<span class="badge badge-warning" title="Portas de base de dados estão bloqueadas por omissão">BD bloqueada (' + escapeHtml(dbName) + ')</span>';
            } else if (p.running === false) {
              portAction = '<span class="badge badge-stopped">Contentor parado</span>';
            } else {
              portAction = '<button class="btn btn-secondary btn-xs" type="button" data-project-expose="1" ' +
                'data-container-id="' + escapeHtml(p.container_id) + '" ' +
                'data-container-name="' + escapeHtml(p.container_name || shortId) + '" ' +
                'data-port="' + escapeHtml(String(port)) + '"' +
                (busy || selfProject || tunnelActionBusy ? ' disabled' : '') + '>Expor túnel</button>';
            }
            return '<tr>' +
              '<td data-label="Contentor"><div class="cell-stack"><div class="name-cell">' + escapeHtml(p.container_name || shortId) + '</div><div class="sub-line">' + escapeHtml(shortId) + '</div></div></td>' +
              '<td data-label="Porta publicada" class="value-mono-sm">' + escapeHtml((p.host_ip || '0.0.0.0') + ':' + port) + ' → ' + escapeHtml(p.container_port || '') + '</td>' +
              '<td data-label="Acesso local"><div class="cell-stack">' + access + '</div></td>' +
              '<td data-label="Ações"><div class="actions">' + portAction + '</div></td>' +
              '</tr>';
          }).join('') + '</tbody></table></div>';
      } else if (containers.length) {
        html += '<div class="notice">Não foi detetada nenhuma porta local publicada. Se o contentor usar <span class="mono">network_mode: host</span>, use a vista <strong>Túnel</strong> e indique a porta manualmente (ex.: 8080).</div>';
      }
    }
    el.innerHTML = html;
  }

  async function exposeProjectPort(containerId, containerName, port, btn) {
    if (tunnelActionBusy) return;
    const p = Number(port);
    if (!isFinite(p) || Math.floor(p) !== p || p < 1 || p > 65535) {
      state.projectError = 'Porta local inválida.';
      renderProject();
      return;
    }
    if (DB_PORT_NAMES[p]) {
      state.projectError = 'A porta ' + p + ' (' + DB_PORT_NAMES[p] + ') é uma porta de base de dados e está bloqueada por omissão.';
      renderProject();
      return;
    }
    state.projectError = '';
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'A expor…';
    }
    try {
      if (!state.tunnelFormInit) {
        const cur = await api('/api/tunnel');
        renderTunnel(cur, true);
      }
      const body = Object.assign({
        container_id: containerId,
        container_name: containerName,
        port: p
      }, currentTunnelInput());
      let st = null;
      try {
        st = await api('/api/tunnel/targets/start', { method: 'POST', body: body });
      } catch (err) {
        const msg = String(err.message || '');
        if (msg.indexOf('já está em execução') !== -1 || msg.indexOf('already running') !== -1) {
          st = await api('/api/tunnel');
        } else {
          try {
            const cur = await api('/api/tunnel');
            renderTunnel(cur, true);
          } catch (_) { /* ignore */ }
          throw err;
        }
      }
      if (st) renderTunnel(st, true);
      if (location.hash === '#tunnel') applyRoute();
      else location.hash = '#tunnel';
    } catch (err) {
      state.projectError = 'Não foi possível expor o contentor: ' + (err.message || 'erro desconhecido');
      renderProject();
    }
  }

  function findContainer(id) {
    if (!state.docker || !Array.isArray(state.docker.containers)) return null;
    return state.docker.containers.find(function (c) { return c.id === id; }) || null;
  }

  function openRemoveDialog(id) {
    const container = findContainer(id);
    if (container && container.self) {
      window.alert('O contentor do próprio PiDeck não pode ser removido.');
      return;
    }
    const dialog = byId('removeDialog');
    if (!dialog) return;
    const name = container ? container.name : id.slice(0, 12);
    const image = container ? container.image : '';
    const running = container ? String(container.state || '').toLowerCase() === 'running' : false;
    state.removeTarget = container ? { id: container.id, name: container.name, running: running } : { id: id, name: name, running: running };
    byId('removeText').textContent = 'Tem a certeza que quer remover o contentor "' + name + '"' +
      (image ? ' (' + image + ')' : '') + '? Esta ação é irreversível e os dados em volumes nomeados não são apagados.';
    byId('removeRunningWarning').hidden = !running;
    byId('removeForce').checked = false;
    const errEl = byId('removeError');
    errEl.hidden = true;
    errEl.textContent = '';
    const confirmBtn = byId('removeConfirm');
    confirmBtn.disabled = false;
    confirmBtn.textContent = 'Remover';
    if (typeof dialog.showModal === 'function') dialog.showModal();
    else dialog.setAttribute('open', '');
  }

  function closeRemoveDialog() {
    const dialog = byId('removeDialog');
    state.removeTarget = null;
    if (!dialog) return;
    if (dialog.open && typeof dialog.close === 'function') dialog.close();
    else dialog.removeAttribute('open');
  }

  async function confirmRemove() {
    const target = state.removeTarget;
    if (!target) return;
    const force = !!(byId('removeForce') && byId('removeForce').checked);
    const btn = byId('removeConfirm');
    const errEl = byId('removeError');
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'A remover…';
    }
    if (errEl) errEl.hidden = true;
    try {
      await api('/api/docker/action', { method: 'POST', body: { id: target.id, action: 'remove', force: force } });
      closeRemoveDialog();
      await refreshDocker();
    } catch (err) {
      if (errEl) {
        errEl.hidden = false;
        errEl.textContent = err.message;
      }
      if (btn) {
        btn.disabled = false;
        btn.textContent = 'Remover';
      }
      refreshDocker();
    }
  }

  byId('removeClose').addEventListener('click', closeRemoveDialog);
  byId('removeCancel').addEventListener('click', closeRemoveDialog);
  byId('removeConfirm').addEventListener('click', confirmRemove);

  async function openLogs(id) {
    const dialog = byId('logsDialog');
    const pre = byId('logsPre');
    const title = byId('logsTitle');
    const container = state.docker && Array.isArray(state.docker.containers)
      ? state.docker.containers.find(function (c) { return c.id === id; })
      : null;
    title.textContent = 'Registos — ' + (container ? container.name : id.slice(0, 12));
    pre.textContent = 'A carregar registos...';
    if (dialog && !dialog.open) {
      if (typeof dialog.showModal === 'function') dialog.showModal();
      else dialog.setAttribute('open', '');
    }
    try {
      const data = await api('/api/docker/logs?id=' + encodeURIComponent(id) + '&tail=300');
      pre.textContent = (data && data.logs) ? data.logs : '(sem registos)';
    } catch (err) {
      pre.textContent = 'Erro ao obter registos: ' + err.message;
    }
  }

  byId('logsClose').addEventListener('click', function () {
    const dialog = byId('logsDialog');
    if (dialog && dialog.open && typeof dialog.close === 'function') dialog.close();
    else if (dialog) dialog.removeAttribute('open');
  });

  // -------------------------------------------------------------------------
  // Cloudflare Tunnel
  // -------------------------------------------------------------------------

  let tunnelActionBusy = false;

  function fmtTunnelStarted(ms) {
    if (!ms) return '';
    try {
      return 'Ativo desde ' + new Date(ms).toLocaleTimeString('pt-PT');
    } catch (_) {
      return 'Ativo';
    }
  }

  function parsePublishedPorts(portsText) {
    const result = [];
    const re = /(?:^|[:,])(\d+)->/g;
    const text = String(portsText || '');
    let m;
    while ((m = re.exec(text)) !== null) {
      const port = Number(m[1]);
      if (port >= 1 && port <= 65535 && result.indexOf(port) === -1) result.push(port);
    }
    return result;
  }

  function selectedTunnelContainer() {
    const sel = byId('tunnelContainerSelect');
    if (!sel || !sel.value || !state.docker || !Array.isArray(state.docker.containers)) return null;
    return state.docker.containers.find(function (c) { return c.id === sel.value; }) || null;
  }

  function updateTunnelPortHint() {
    const hint = byId('tunnelPortHint');
    if (!hint) return;
    const container = selectedTunnelContainer();
    const input = byId('tunnelPort');
    const currentPort = input ? Number(input.value) : 0;
    const dbName = DB_PORT_NAMES[currentPort];
    const dbWarning = dbName
      ? ' <strong class="tunnel-row-error">A porta ' + currentPort + ' (' + escapeHtml(dbName) + ') é uma porta de base de dados e está bloqueada por omissão.</strong>'
      : '';
    const base = ' O cloudflared aponta para <span class="mono">http://127.0.0.1:&lt;porta&gt;</span>.';
    if (!container) {
      hint.innerHTML = 'As portas publicadas no anfitrião são preenchidas automaticamente.' + base + dbWarning;
      return;
    }
    const published = parsePublishedPorts(container.ports);
    const dockerPorts = container.ports
      ? 'Portas Docker: <span class="mono">' + escapeHtml(container.ports) + '</span>. '
      : 'O contentor não anuncia portas publicadas. ';
    const portInfo = published.length
      ? 'Portas locais publicadas: <span class="mono">' + escapeHtml(published.join(', ')) + '</span>.'
      : 'Indique a porta local do anfitrião se o contentor usar a rede do anfitrião.';
    hint.innerHTML = dockerPorts + portInfo + base + dbWarning;
  }

  function syncTunnelContainerOptions() {
    const select = byId('tunnelContainerSelect');
    if (!select) return;
    const containers = state.docker && state.docker.available && state.docker.daemon_running && Array.isArray(state.docker.containers)
      ? state.docker.containers.filter(function (c) {
          return !c.self && String(c.state || '').toLowerCase() === 'running';
        })
      : [];
    const pending = state.tunnelPendingContainer;
    const current = select.value;
    const key = containers.map(function (c) {
      return String(c.id || '') + ':' + String(c.name || '');
    }).join('|');
    if (select.dataset.optionsKey !== key) {
      select.dataset.optionsKey = key;
      if (!containers.length) {
        select.innerHTML = '<option value="">Nenhum contentor ativo disponível</option>';
      } else {
        let html = '<option value="">Selecione um contentor ativo…</option>';
        containers.forEach(function (c) {
          html += '<option value="' + escapeHtml(c.id) + '">' +
            escapeHtml(c.name || String(c.id || '').slice(0, 12)) + '</option>';
        });
        select.innerHTML = html;
      }
    }
    const selectable = containers.map(function (c) { return c.id; });
    let desired = '';
    if (pending && selectable.indexOf(pending) !== -1) {
      desired = pending;
      state.tunnelPendingContainer = null;
      const pendingContainer = containers.find(function (c) { return c.id === pending; });
      const ports = pendingContainer ? parsePublishedPorts(pendingContainer.ports) : [];
      const pendingPort = state.tunnelPendingPort;
      state.tunnelPendingPort = null;
      const input = byId('tunnelPort');
      if (input && pendingPort) input.value = String(pendingPort);
      else if (input && ports.length) input.value = String(ports[0]);
    } else if (current && selectable.indexOf(current) !== -1) {
      desired = current;
    }
    select.value = desired;
    select.disabled = tunnelActionBusy || !containers.length;
    updateTunnelPortHint();
    const addBtn = byId('tunnelAddBtn');
    if (addBtn) addBtn.disabled = tunnelActionBusy || !desired;
  }

  function onTunnelContainerChange() {
    const select = byId('tunnelContainerSelect');
    const input = byId('tunnelPort');
    const container = selectedTunnelContainer();
    if (input && container) {
      const ports = parsePublishedPorts(container.ports);
      input.value = ports.length ? String(ports[0]) : '';
    }
    updateTunnelPortHint();
    const addBtn = byId('tunnelAddBtn');
    if (addBtn) addBtn.disabled = tunnelActionBusy || !select || !select.value;
  }

  async function refreshTunnel() {
    if (tunnelBusy || !getToken()) return;
    tunnelBusy = true;
    try {
      const st = await api('/api/tunnel');
      renderTunnel(st, !state.tunnelFormInit);
    } catch (err) {
      if (state.route === 'tunnel') {
        renderTunnel({
          installed: false,
          running: false,
          active: 0,
          mode: state.tunnelMode || 'quick',
          domain: '',
          token_set: false,
          config_path: '',
          targets: [],
          error: err.message,
          security_warnings: []
        }, false);
      }
    } finally {
      tunnelBusy = false;
    }
  }

  function syncTunnelForm(st, force) {
    if (!force && state.tunnelFormInit) return;
    state.tunnelFormInit = true;
    state.tunnelMode = st.mode === 'token' ? 'token' : 'quick';
    const domain = byId('tunnelDomain');
    if (domain) domain.value = st.domain || '';
    const token = byId('tunnelToken');
    if (token) {
      token.value = '';
      token.placeholder = st.token_set ? 'Token guardado — deixe vazio para manter' : 'Cole aqui o token do túnel';
    }
    const hint = byId('tunnelTokenHint');
    if (hint) {
      hint.textContent = st.token_set
        ? 'Token guardado — deixe vazio para manter o token atual.'
        : 'O token é guardado localmente e nunca é reenviado para a interface.';
    }
  }

  function updateTunnelExposeNotice(st) {
    const el = byId('tunnelExposeNotice');
    if (!el) return;
    const mode = state.tunnelMode === 'token' ? 'token' : 'quick';
    const tokenEl = byId('tunnelToken');
    const domainEl = byId('tunnelDomain');
    const tokenReady = !!(st && st.token_set) || !!(tokenEl && tokenEl.value.trim());
    const domain = String((domainEl && domainEl.value.trim()) || (st && st.domain) || '').replace(/^https?:\/\//i, '');
    if (mode === 'quick') {
      el.className = 'notice';
      el.innerHTML = '<strong>Túnel rápido temporário:</strong> sem domínio próprio é criado automaticamente um URL <span class="mono">https://*.trycloudflare.com</span> para cada contentor. O URL é temporário e muda quando o túnel é reiniciado; o DNS pode levar até cerca de 1 minuto a propagar.';
      return;
    }
    if (!tokenReady) {
      el.className = 'notice notice-danger';
      el.innerHTML = '<strong>Domínio próprio:</strong> indique o token do Cloudflare Tunnel na secção <strong>Modo e Configuração</strong> e guarde antes de expor.';
      return;
    }
    if (!domain) {
      el.className = 'notice';
      el.innerHTML = '<strong>Domínio próprio:</strong> indique o domínio configurado no painel Cloudflare (ex.: <span class="mono">app.exemplo.com</span>) na secção <strong>Modo e Configuração</strong>.';
      return;
    }
    el.className = 'notice';
    el.innerHTML = '<strong>Domínio próprio:</strong> será usado <span class="mono">https://' + escapeHtml(domain) + '</span>. No painel Cloudflare, o <strong>Public Hostname</strong> deve apontar para <span class="mono">http://127.0.0.1:&lt;porta&gt;</span>. Em modo token apenas um contentor pode estar ativo de cada vez.';
  }

  function renderTunnelMode(st) {
    const mode = state.tunnelMode === 'token' ? 'token' : 'quick';
    const running = !!(st && st.running);
    const locked = running || tunnelActionBusy;
    $$('[data-tunnel-mode]').forEach(function (p) {
      p.classList.toggle('active', p.dataset.tunnelMode === mode);
      p.disabled = locked;
    });
    const quickInfo = byId('tunnelQuickInfo');
    const tokenForm = byId('tunnelTokenForm');
    if (quickInfo) quickInfo.hidden = mode !== 'quick';
    if (tokenForm) tokenForm.hidden = mode !== 'token';
    setText('tunnelModeBadge', mode === 'token' ? 'Domínio próprio' : 'Rápido');
    const tokenInput = byId('tunnelToken');
    const domainInput = byId('tunnelDomain');
    if (tokenInput) tokenInput.disabled = locked;
    if (domainInput) domainInput.disabled = locked;
    updateTunnelExposeNotice(st);
  }

  function setTunnelMode(mode) {
    if (tunnelActionBusy) return;
    if (state.tunnel && state.tunnel.running) return;
    state.tunnelMode = mode === 'token' ? 'token' : 'quick';
    renderTunnelMode(state.tunnel);
  }

  function renderTunnelTargets(st) {
    const body = byId('tunnelTargetsBody');
    if (!body) return;
    const targets = Array.isArray(st.targets) ? st.targets : [];
    if (!targets.length) {
      body.innerHTML = '<tr><td colspan="6" class="empty-cell">Nenhum contentor exposto. Selecione um contentor ativo acima, confirme a porta local e clique em Expor contentor.</td></tr>';
      return;
    }
    const installed = !!st.installed;
    const busy = tunnelActionBusy;
    body.innerHTML = targets.map(function (t) {
      const id = escapeHtml(t.id || '');
      const name = escapeHtml(t.container_name || String(t.container_id || '').slice(0, 12));
      const shortId = escapeHtml(String(t.container_id || '').slice(0, 12));
      const running = !!t.running;
      const modeLabel = t.mode === 'token' ? 'Token' : 'Rápido';
      let statusHtml = running
        ? '<span class="badge badge-success"><span class="dot"></span>Ativo</span>'
        : '<span class="badge badge-stopped"><span class="dot"></span>Parado</span>';
      if (running && (t.started_at || t.pid)) {
        const meta = [];
        if (t.pid) meta.push('PID ' + t.pid);
        if (t.started_at) meta.push(fmtTunnelStarted(t.started_at));
        statusHtml += '<div class="sub-line">' + escapeHtml(meta.join(' • ')) + '</div>';
      }
      if (!running && t.enabled) {
        statusHtml += '<div class="sub-line">Retoma automaticamente no arranque do PiDeck</div>';
      }
      if (t.error) {
        statusHtml += '<div class="sub-line tunnel-row-error">' + escapeHtml(t.error) + '</div>';
      }
      const url = t.url || '';
      let urlHtml = '<span class="value-mono-sm muted">—</span>';
      if (url) {
        urlHtml = '<div class="tunnel-target-url-row"><code class="tunnel-target-url">' + escapeHtml(url) + '</code>' +
          '<button class="btn btn-secondary btn-xs" type="button" data-tunnel-action="copy" data-target-id="' + id + '" title="Copiar URL público">Copiar</button></div>';
        if (t.mode !== 'token') {
          urlHtml += '<div class="sub-line">Aguarde até ~1 min após criar o túnel. Se o browser der erro de DNS, abra em janela anónima ou limpe a cache DNS.</div>';
        }
      } else if (t.mode === 'token' && st.domain) {
        urlHtml = '<span class="value-mono-sm muted">https://' + escapeHtml(st.domain) + ' (inativo)</span>';
      }
      let actions = '';
      if (running) {
        actions += '<button class="btn btn-danger btn-xs" type="button" data-tunnel-action="stop" data-target-id="' + id + '"' + (busy ? ' disabled' : '') + '>Parar</button>';
      } else {
        actions += '<button class="btn btn-primary btn-xs" type="button" data-tunnel-action="start" data-target-id="' + id + '"' + ((busy || !installed) ? ' disabled' : '') + '>Iniciar</button>';
        actions += '<button class="btn btn-danger btn-xs" type="button" data-tunnel-action="remove" data-target-id="' + id + '"' + (busy ? ' disabled' : '') + '>Remover</button>';
      }
      return '<tr>' +
        '<td data-label="Contentor"><div class="cell-stack"><div class="name-cell">' + name + '</div><div class="sub-line">' + shortId + '</div></div></td>' +
        '<td data-label="Porta local" class="value-mono-sm">' + escapeHtml(t.local_url || ('127.0.0.1:' + (t.port || ''))) + '</td>' +
        '<td data-label="Modo" class="value-mono-sm muted">' + modeLabel + '</td>' +
        '<td data-label="Estado"><div class="cell-stack">' + statusHtml + '</div></td>' +
        '<td data-label="URL público"><div class="cell-stack">' + urlHtml + '</div></td>' +
        '<td data-label="Ações"><div class="actions">' + actions + '</div></td>' +
        '</tr>';
    }).join('');
  }

  function renderTunnel(st, forceSync) {
    st = st || {};
    if (!Array.isArray(st.targets)) st.targets = [];
    state.tunnel = st;
    const running = !!st.running;
    const installed = !!st.installed;
    const mode = st.mode === 'token' ? 'token' : 'quick';
    const warnings = Array.isArray(st.security_warnings) ? st.security_warnings : [];
    const targets = st.targets;
    const active = Number(st.active) || 0;

    const navBadge = byId('navTunnelBadge');
    if (navBadge) {
      navBadge.hidden = !running;
      navBadge.textContent = active > 1 ? String(active) : 'ON';
    }

    setText('tunnelStatState', running ? 'Ligado' : 'Desligado');
    setText('tunnelStatStateSub', running
      ? (active + (active === 1 ? ' contentor ativo' : ' contentores ativos'))
      : 'Sem túneis ativos');
    setText('tunnelStatTargets', active + ' / ' + targets.length);
    setText('tunnelStatTargetsSub', targets.length ? 'ativos / adicionados' : 'Nenhum contentor adicionado');
    setText('tunnelStatMode', mode === 'token' ? 'Token' : 'Rápido');
    setText('tunnelStatModeSub', mode === 'token' ? 'Domínio próprio' : 'URL temporário por contentor');
    setText('tunnelStatBinary', installed ? 'Disponível' : 'Não encontrado');
    setText('tunnelStatBinarySub', installed ? 'cloudflared no PATH' : 'Instale cloudflared ou use Docker');

    const statusBadge = byId('tunnelStatusBadge');
    if (statusBadge) statusBadge.className = 'badge ' + (running ? 'badge-success' : 'badge-stopped');
    setText('tunnelStatusText', running ? ('Ligado (' + active + ')') : 'Desligado');
    const stopAllBtn = byId('tunnelStopAllBtn');
    if (stopAllBtn) {
      stopAllBtn.hidden = !running;
      stopAllBtn.disabled = !running || tunnelActionBusy;
      stopAllBtn.textContent = active > 1 ? 'Parar todos (' + active + ')' : 'Parar todos';
    }

    setText('tunnelConfigPath', st.config_path || '—');

    const secEl = byId('tunnelSecurity');
    if (secEl) {
      if (warnings.length) {
        secEl.hidden = false;
        secEl.className = 'notice notice-danger';
        const lead = running ? 'Túneis públicos ativos com configuração insegura!' : 'Aviso de segurança antes de expor contentores:';
        secEl.innerHTML = '<strong>' + lead + '</strong> ' + warnings.map(escapeHtml).join(' ') +
          (running ? ' Pare os túneis ou corrija estas definições imediatamente.' : ' Corrija estas definições antes de expor serviços publicamente.');
      } else {
        secEl.hidden = true;
        secEl.innerHTML = '';
      }
    }

    const errEl = byId('tunnelError');
    if (errEl) {
      if (state.tunnelActionError) {
        errEl.hidden = false;
        errEl.className = 'notice notice-danger';
        errEl.textContent = state.tunnelActionError;
      } else if (st.error) {
        errEl.hidden = false;
        errEl.className = 'notice notice-danger';
        errEl.textContent = st.error;
      } else if (!installed) {
        errEl.hidden = false;
        errEl.className = 'notice';
        errEl.textContent = 'cloudflared não foi encontrado neste sistema. Na imagem Docker do PiDeck já vem incluído; localmente instale o binário cloudflared e reinicie o PiDeck.';
      } else {
        errEl.hidden = true;
        errEl.textContent = '';
      }
    }

    syncTunnelForm(st, forceSync);
    renderTunnelMode(st);
    renderTunnelTargets(st);
    syncTunnelContainerOptions();

    const saveBtn = byId('tunnelSaveBtn');
    if (saveBtn) saveBtn.disabled = running || tunnelActionBusy;
  }

  function currentTunnelInput() {
    const tokenEl = byId('tunnelToken');
    const domainEl = byId('tunnelDomain');
    return {
      mode: state.tunnelMode === 'token' ? 'token' : 'quick',
      token: tokenEl ? tokenEl.value : '',
      domain: domainEl ? domainEl.value : ''
    };
  }

  function findTunnelTarget(id) {
    if (!state.tunnel || !Array.isArray(state.tunnel.targets)) return null;
    return state.tunnel.targets.find(function (t) { return t.id === id; }) || null;
  }

  function showTunnelActionError(message) {
    state.tunnelActionError = message || '';
    const errEl = byId('tunnelError');
    if (!errEl) return;
    if (message) {
      errEl.hidden = false;
      errEl.className = 'notice notice-danger';
      errEl.textContent = message;
    } else {
      errEl.hidden = true;
      errEl.textContent = '';
    }
  }

  function setTunnelActionBusy(busy) {
    tunnelActionBusy = busy;
    if (state.tunnel) renderTunnel(state.tunnel, false);
  }

  async function saveTunnelConfig() {
    if (tunnelActionBusy) return;
    state.tunnelActionError = '';
    setTunnelActionBusy(true);
    try {
      const st = await api('/api/tunnel/config', { method: 'POST', body: currentTunnelInput() });
      tunnelActionBusy = false;
      renderTunnel(st, true);
    } catch (err) {
      setTunnelActionBusy(false);
      showTunnelActionError(err.message);
    }
  }

  async function addTunnelTarget() {
    if (tunnelActionBusy) return;
    const select = byId('tunnelContainerSelect');
    const portEl = byId('tunnelPort');
    const container = selectedTunnelContainer();
    const port = Number(portEl ? portEl.value : 0);
    if (!select || !select.value || !container) {
      showTunnelActionError('Selecione um contentor ativo.');
      return;
    }
    if (!isFinite(port) || Math.floor(port) !== port || port < 1 || port > 65535) {
      showTunnelActionError('Indique uma porta local válida (entre 1 e 65535).');
      return;
    }
    state.tunnelActionError = '';
    setTunnelActionBusy(true);
    try {
      let st = null;
      try {
        st = await api('/api/tunnel/targets/start', {
          method: 'POST',
          body: Object.assign({
            container_id: container.id,
            container_name: container.name,
            port: port
          }, currentTunnelInput())
        });
      } catch (err) {
        const msg = String(err.message || '');
        let cur = null;
        try { cur = await api('/api/tunnel'); } catch (_) { /* ignore */ }
        if (msg.indexOf('já está em execução') !== -1 || msg.indexOf('already running') !== -1) {
          tunnelActionBusy = false;
          if (cur) renderTunnel(cur, true);
          else renderTunnel(state.tunnel, false);
          return;
        }
        tunnelActionBusy = false;
        renderTunnel(cur || state.tunnel, false);
        showTunnelActionError(msg || 'Não foi possível expor o contentor.');
        return;
      }
      tunnelActionBusy = false;
      renderTunnel(st, true);
    } catch (err) {
      setTunnelActionBusy(false);
      showTunnelActionError(err.message || 'Não foi possível expor o contentor.');
    }
  }

  async function startTunnelTarget(id) {
    if (tunnelActionBusy) return;
    const target = findTunnelTarget(id);
    if (!target) return;
    state.tunnelActionError = '';
    setTunnelActionBusy(true);
    try {
      const body = Object.assign({
        container_id: target.container_id,
        container_name: target.container_name,
        port: target.port
      }, currentTunnelInput());
      const st = await api('/api/tunnel/targets/start', { method: 'POST', body: body });
      tunnelActionBusy = false;
      renderTunnel(st, true);
    } catch (err) {
      let cur = null;
      try { cur = await api('/api/tunnel'); } catch (_) { /* ignore */ }
      tunnelActionBusy = false;
      renderTunnel(cur || state.tunnel, false);
      showTunnelActionError(err.message || 'Não foi possível iniciar o túnel.');
    }
  }

  async function stopTunnelTarget(id) {
    if (tunnelActionBusy) return;
    const target = findTunnelTarget(id);
    const label = target && target.container_name ? target.container_name : id;
    if (!window.confirm('Parar o túnel de "' + label + '"? O contentor e a base de dados continuam a correr.')) return;
    state.tunnelActionError = '';
    setTunnelActionBusy(true);
    try {
      const st = await api('/api/tunnel/targets/stop', { method: 'POST', body: { id: id } });
      tunnelActionBusy = false;
      renderTunnel(st, false);
    } catch (err) {
      setTunnelActionBusy(false);
      showTunnelActionError(err.message);
    }
  }

  async function removeTunnelTarget(id) {
    if (tunnelActionBusy) return;
    const target = findTunnelTarget(id);
    const label = target && target.container_name ? target.container_name : id;
    if (!window.confirm('Remover o contentor exposto "' + label + '" da lista de túneis? O contentor não é parado.')) return;
    state.tunnelActionError = '';
    setTunnelActionBusy(true);
    try {
      const st = await api('/api/tunnel/targets/remove', { method: 'POST', body: { id: id } });
      tunnelActionBusy = false;
      renderTunnel(st, false);
    } catch (err) {
      setTunnelActionBusy(false);
      showTunnelActionError(err.message);
    }
  }

  async function stopAllTunnels() {
    if (tunnelActionBusy) return;
    if (!window.confirm('Parar todos os túneis ativos? Os contentores e bases de dados continuam a correr.')) return;
    state.tunnelActionError = '';
    setTunnelActionBusy(true);
    try {
      const st = await api('/api/tunnel/stop', { method: 'POST' });
      tunnelActionBusy = false;
      renderTunnel(st, false);
    } catch (err) {
      setTunnelActionBusy(false);
      showTunnelActionError(err.message);
    }
  }

  function legacyCopyText(text) {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand('copy'); } catch (_) { ok = false; }
    document.body.removeChild(ta);
    return ok;
  }

  async function copyTextValue(text) {
    let copied = false;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
        copied = true;
      }
    } catch (_) {
      copied = false;
    }
    if (!copied) copied = legacyCopyText(text);
    return copied;
  }

  async function copyTunnelTargetUrl(id, btn) {
    const target = findTunnelTarget(id);
    const url = target && target.url;
    if (!url) return;
    const copied = await copyTextValue(url);
    if (!copied) {
      window.prompt('Copie o URL do túnel:', url);
      return;
    }
    if (btn) {
      const old = btn.textContent;
      btn.textContent = 'Copiado!';
      setTimeout(function () {
        if (btn.isConnected) btn.textContent = old;
      }, 1800);
    }
  }

  function handleTunnelAction(action, id, btn) {
    if (action === 'start') startTunnelTarget(id);
    else if (action === 'stop') stopTunnelTarget(id);
    else if (action === 'remove') removeTunnelTarget(id);
    else if (action === 'copy') copyTunnelTargetUrl(id, btn);
  }

  const tunnelAddBtn = byId('tunnelAddBtn');
  if (tunnelAddBtn) tunnelAddBtn.addEventListener('click', addTunnelTarget);
  const tunnelStopAllBtn = byId('tunnelStopAllBtn');
  if (tunnelStopAllBtn) tunnelStopAllBtn.addEventListener('click', stopAllTunnels);
  const tunnelSaveBtn = byId('tunnelSaveBtn');
  if (tunnelSaveBtn) tunnelSaveBtn.addEventListener('click', saveTunnelConfig);
  const tunnelContainerSelect = byId('tunnelContainerSelect');
  if (tunnelContainerSelect) tunnelContainerSelect.addEventListener('change', onTunnelContainerChange);
  const tunnelPortInput = byId('tunnelPort');
  if (tunnelPortInput) tunnelPortInput.addEventListener('input', updateTunnelPortHint);
  ['tunnelToken', 'tunnelDomain'].forEach(function (id) {
    const el = byId(id);
    if (el) el.addEventListener('input', function () { updateTunnelExposeNotice(state.tunnel); });
  });
  const toggleTunnelToken = byId('toggleTunnelToken');
  if (toggleTunnelToken) {
    toggleTunnelToken.addEventListener('click', function () {
      const input = byId('tunnelToken');
      if (!input) return;
      const isPassword = input.type === 'password';
      input.type = isPassword ? 'text' : 'password';
      const icon = byId('toggleTunnelTokenIcon');
      if (icon) icon.setAttribute('href', isPassword ? '#icon-eye-off' : '#icon-eye');
      toggleTunnelToken.setAttribute('aria-label', isPassword ? 'Ocultar token' : 'Mostrar token');
    });
  }

  // -------------------------------------------------------------------------
  // Processes
  // -------------------------------------------------------------------------

  function renderProcesses(list) {
    state.processes = Array.isArray(list) ? list : [];
    const totalMem = state.metrics ? Number(state.metrics.memory_total_mb) || 0 : 0;
    setText('procCount', state.processes.length ? (state.processes.length + ' processos (maiores por memória)') : 'Sem dados');
    const body = byId('processTableBody');
    if (!body) return;
    if (!state.processes.length) {
      body.innerHTML = '<tr><td colspan="5" class="empty-cell">Não foi possível obter a lista de processos.</td></tr>';
      return;
    }
    body.innerHTML = state.processes.map(function (p) {
      const pct = totalMem > 0 ? (Number(p.mem_mb) || 0) / totalMem * 100 : 0;
      return '<tr>' +
        '<td data-label="PID" class="value-mono-sm muted">' + escapeHtml(p.pid) + '</td>' +
        '<td data-label="Processo" class="name-cell">' + escapeHtml(p.name) + '</td>' +
        '<td data-label="Threads" class="value-mono-sm">' + (p.threads || '—') + '</td>' +
        '<td data-label="Memória RAM" class="value-mono-sm">' + fmtMem(p.mem_mb) + '</td>' +
        '<td data-label="% da RAM" class="value-mono-sm muted">' + pct.toFixed(1) + '%</td>' +
        '</tr>';
    }).join('');
  }

  // -------------------------------------------------------------------------
  // Terminal
  // -------------------------------------------------------------------------

  const termForm = byId('termForm');
  const termInput = byId('termInput');
  const termOutput = byId('termOutput');
  const termShortcuts = byId('termShortcuts');

  function terminalPrint(text, cls) {
    if (!termOutput) return;
    const div = document.createElement('div');
    div.className = 'term-line' + (cls ? ' ' + cls : '');
    const value = String(text == null ? '' : text).replace(/\r\n/g, '\n');
    div.textContent = value === '' ? '\u00a0' : value;
    termOutput.appendChild(div);
    termOutput.scrollTop = termOutput.scrollHeight;
  }

  function initTerminal(m) {
    if (state.term || !m) return;
    const hostname = m.hostname || 'localhost';
    const user = state.username || 'admin';
    const isWin = m.os === 'windows';
    state.term = { user: user, hostname: hostname, isWin: isWin };

    setText('termChipHost', user + '@' + hostname + ' (' + (m.local_ip || 'local') + ')');
    setText('termHeadHost', (isWin ? 'cmd' : 'sh') + ' • ' + user + '@' + hostname);
    setText('termHeadInfo', ((m.os_name || m.os || '') + ' ' + (m.os_version || '')).trim() || '—');
    setText('termPrompt', isWin ? (user + '@' + hostname + '>') : (user + '@' + hostname + ':~$'));
    setText('termFootShell', isWin ? 'Shell local: cmd.exe • Diretório inicial: pasta pessoal' : 'Shell local: sh • Diretório inicial: pasta pessoal');

    const cmds = isWin
      ? ['ipconfig', 'systeminfo', 'tasklist', 'docker ps', 'ver']
      : ['ip addr', 'uname -a', 'df -h', 'free -m', 'docker ps'];
    if (termShortcuts) {
      termShortcuts.innerHTML = '<span class="shortcut-label">Atalhos:</span>' +
        cmds.map(function (c) {
          return '<button class="btn btn-elevated btn-sm term-shortcut" type="button" data-cmd="' + escapeHtml(c) + '">' + escapeHtml(c) + '</button>';
        }).join('') +
        '<button class="btn btn-elevated btn-sm" type="button" id="clearTerminal"><svg class="icon icon-sm"><use href="#icon-trash"></use></svg>Limpar</button>';
    }

    if (termOutput) termOutput.innerHTML = '';
    terminalPrint('PiDeck Terminal local — ' + (m.os_name || m.os || 'sistema') + ' (' + (m.arch || '—') + ')', 'term-muted');
    terminalPrint('Anfitrião: ' + hostname + ' • Utilizador: ' + user, 'term-muted');
    terminalPrint('Aviso: os comandos são executados neste computador com os privilégios do servidor.', 'term-error');
    terminalPrint(isWin ? 'Escreva um comando e pressione Enter. Use "cls" para limpar o ecrã.' : 'Escreva um comando e pressione Enter. Use "clear" para limpar o ecrã.', 'term-muted');
    terminalPrint('');
  }

  async function execTerminalCommand(cmd) {
    cmd = String(cmd || '').trim();
    if (!cmd || state.termBusy) return;
    if (/^(clear|cls)$/i.test(cmd)) {
      if (termOutput) termOutput.innerHTML = '';
      return;
    }
    if (!state.term) initTerminal(state.metrics || { hostname: 'localhost', os: 'windows' });
    const prompt = byId('termPrompt') ? byId('termPrompt').textContent : '';
    terminalPrint(prompt + ' ' + cmd);
    state.termBusy = true;
    const submit = byId('termSubmit');
    if (submit) submit.disabled = true;
    try {
      const res = await api('/api/terminal', { method: 'POST', body: { command: cmd } });
      if (res.output) terminalPrint(res.output);
      if (res.timed_out) {
        terminalPrint('[tempo limite excedido]', 'term-error');
      } else if (res.exit_code !== 0) {
        terminalPrint('[código de saída: ' + res.exit_code + ' • ' + res.duration_ms + ' ms]', 'term-error');
      }
    } catch (err) {
      terminalPrint('Erro: ' + err.message, 'term-error');
    } finally {
      state.termBusy = false;
      if (submit) submit.disabled = false;
      if (termInput) termInput.focus();
      if (termOutput) termOutput.scrollTop = termOutput.scrollHeight;
    }
  }

  termForm.addEventListener('submit', function (e) {
    e.preventDefault();
    const cmd = termInput.value;
    termInput.value = '';
    execTerminalCommand(cmd);
  });

  // -------------------------------------------------------------------------
  // File manager
  // -------------------------------------------------------------------------

  function rootBaseName(root) {
    const parts = String(root || '').split(/[\\/]/).filter(Boolean);
    return parts.length ? parts[parts.length - 1] : 'Início';
  }

  function renderFileStorage(m) {
    const disk = (m && m.disk) || {};
    const total = Number(disk.total_gb) || 0;
    const used = Number(disk.used_gb) || 0;
    const pct = total > 0 ? clampPct(used / total * 100) : 0;
    setText('fileStorageLabel', disk.label || ('Armazenamento (' + (disk.mount || '—') + ')'));
    setText('fileStoragePercent', total > 0 ? pct.toFixed(1) + '%' : '—');
    setText('fileStorageValue', total > 0 ? fmtGB(used) + ' / ' + fmtGB(total) : '—');
    const bar = byId('fileStorageBar');
    if (bar) {
      bar.style.width = pct.toFixed(1) + '%';
      bar.className = 'bar-fill ' + (pct >= 85 ? 'warning' : 'success');
    }
  }

  async function loadFiles(rel) {
    const body = byId('filesTableBody');
    if (body) body.innerHTML = '<tr><td colspan="5" class="empty-cell">A carregar ficheiros…</td></tr>';
    try {
      const listing = await api('/api/files?path=' + encodeURIComponent(rel || ''));
      state.filesLoaded = true;
      state.filePath = listing.path || '';
      state.files = Array.isArray(listing.entries) ? listing.entries : [];
      state.fileListing = listing;
      if (!state.filePath) {
        state.fileRootEntries = state.files.filter(function (e) { return e.is_dir; });
      }
      renderFiles();
    } catch (err) {
      state.files = [];
      const body2 = byId('filesTableBody');
      if (body2) body2.innerHTML = '<tr><td colspan="5" class="empty-cell">Erro ao listar: ' + escapeHtml(err.message) + '</td></tr>';
    }
  }

  function renderFiles() {
    const listing = state.fileListing || { root: '', path: state.filePath || '' };
    const currentPath = listing.path || '';
    const rootName = rootBaseName(listing.root);

    // Breadcrumb
    const crumb = byId('filesBreadcrumb');
    if (crumb) {
      let html = '<svg class="icon"><use href="#icon-folder"></use></svg>';
      html += '<button type="button" data-file-path="" class="' + (currentPath ? '' : 'current') + '">' + escapeHtml(rootName) + '</button>';
      if (currentPath) {
        const segs = currentPath.split('/').filter(Boolean);
        let acc = '';
        segs.forEach(function (seg, i) {
          acc = acc ? acc + '/' + seg : seg;
          const last = i === segs.length - 1;
          html += '<span class="sep">/</span><button type="button" data-file-path="' + escapeHtml(acc) + '" class="' + (last ? 'current' : '') + '">' + escapeHtml(seg) + '</button>';
        });
      }
      crumb.innerHTML = html;
    }

    // Shortcuts
    const sc = byId('fileShortcuts');
    if (sc) {
      let html = '<button type="button" class="shortcut-item' + (currentPath === '' ? ' active' : '') + '" data-file-path="">' +
        '<svg class="icon" style="color:var(--primary)"><use href="#icon-home"></use></svg>' + escapeHtml(rootName) + '</button>';
      state.fileRootEntries.slice(0, 8).forEach(function (e) {
        const active = currentPath === e.name || currentPath.indexOf(e.name + '/') === 0;
        html += '<button type="button" class="shortcut-item' + (active ? ' active' : '') + '" data-file-path="' + escapeHtml(e.name) + '">' +
          '<svg class="icon" style="color:var(--primary)"><use href="#icon-folder"></use></svg>' + escapeHtml(e.name) + '</button>';
      });
      sc.innerHTML = html;
    }

    // Table
    const body = byId('filesTableBody');
    if (body) {
      const q = state.fileFilter.trim().toLowerCase();
      const entries = state.files.filter(function (e) {
        return !q || String(e.name).toLowerCase().indexOf(q) !== -1;
      });
      if (!entries.length) {
        body.innerHTML = '<tr><td colspan="5" class="empty-cell">' + (state.files.length ? 'Nenhum ficheiro corresponde ao filtro.' : 'Pasta vazia.') + '</td></tr>';
      } else {
        body.innerHTML = entries.map(function (e) {
          const fullPath = currentPath ? currentPath + '/' + e.name : e.name;
          const icon = e.is_dir ? 'icon-folder' : 'icon-file';
          const iconColor = e.is_dir ? 'style="color:var(--primary)"' : 'style="color:var(--on-surface-muted)"';
          const action = e.is_dir ? 'Abrir' : 'Ver';
          return '<tr>' +
            '<td data-label="Nome"><span class="file-name-cell"><svg class="icon" ' + iconColor + '><use href="#' + icon + '"></use></svg>' +
            '<span>' + escapeHtml(e.name) + (e.is_dir ? '/' : '') + '</span></span></td>' +
            '<td data-label="Tamanho" class="value-mono-sm muted">' + (e.is_dir ? '—' : fmtSize(e.size)) + '</td>' +
            '<td data-label="Permissões" class="value-mono-sm muted">' + escapeHtml(e.mode || '—') + '</td>' +
            '<td data-label="Modificado" class="value-mono-sm muted">' + escapeHtml(fmtDateTime(e.mod_time)) + '</td>' +
            '<td data-label="Ações"><button class="btn btn-secondary btn-xs" type="button" data-file-open="' + escapeHtml(fullPath) + '" data-file-dir="' + (e.is_dir ? '1' : '0') + '">' + action + '</button></td>' +
            '</tr>';
        }).join('');
      }
    }

    if (state.metrics) renderFileStorage(state.metrics);
  }

  async function loadFilePreview(path) {
    const wrap = byId('filePreviewWrap');
    const code = byId('filePreviewCode');
    const meta = byId('filePreviewMeta');
    setText('filePreviewName', path.split('/').pop());
    meta.textContent = 'A carregar...';
    code.textContent = '';
    wrap.hidden = false;
    try {
      const data = await api('/api/file?path=' + encodeURIComponent(path));
      setText('filePreviewName', data.name || path.split('/').pop());
      const kind = data.binary ? 'Binário' : (data.truncated ? 'Texto (pré-visualização truncada)' : 'Texto');
      meta.textContent = kind + ' • ' + fmtSize(data.size) + ' • ' + data.path;
      code.textContent = data.binary
        ? 'Pré-visualização não disponível para ficheiros binários.'
        : (data.content || '(ficheiro vazio)');
    } catch (err) {
      meta.textContent = 'Erro';
      code.textContent = err.message;
    }
  }

  byId('filesSearch').addEventListener('input', function (e) {
    state.fileFilter = e.target.value;
    renderFiles();
  });
  byId('filesHome').addEventListener('click', function () { loadFiles(''); });
  byId('filesRefresh').addEventListener('click', function () { loadFiles(state.filePath || ''); });

  byId('filesBreadcrumb').addEventListener('click', function (e) {
    const btn = e.target.closest('[data-file-path]');
    if (!btn) return;
    loadFiles(btn.dataset.filePath || '');
  });
  byId('fileShortcuts').addEventListener('click', function (e) {
    const btn = e.target.closest('[data-file-path]');
    if (!btn) return;
    loadFiles(btn.dataset.filePath || '');
  });
  byId('filesTableBody').addEventListener('click', function (e) {
    const btn = e.target.closest('[data-file-open]');
    if (!btn) return;
    const path = btn.dataset.fileOpen;
    if (btn.dataset.fileDir === '1') loadFiles(path);
    else loadFilePreview(path);
  });

  // -------------------------------------------------------------------------
  // Settings (real read-only info)
  // -------------------------------------------------------------------------

  function renderSettings() {
    const m = state.metrics;
    const sys = state.system || {};
    if (!m && !sys.hostname) return;

    const hostname = (m && m.hostname) || sys.hostname || '—';
    setText('setHostname', hostname);
    setText('setOsName', (m && m.os_name) || sys.os_name || '—');
    setText('setOsVersion', (m && m.os_version) || sys.os_version || '—');
    setText('setArch', (m && m.arch) || sys.arch || '—');
    setText('setCpuModel', (m && m.cpu_model) || sys.cpu_model || '—');
    setText('setCores', ((m && m.num_cpu) || sys.num_cpu || 0) + ' lógicos');
    const totalMB = (m && m.memory_total_mb) || sys.memory_total_mb || 0;
    setText('setMemoryTotal', totalMB ? Math.round(totalMB) + ' MB' : '—');
    setText('setUptime', m ? fmtUptime(m.uptime_sec) : '—');
    setText('setGoVersion', (m && m.go_version) || sys.go_version || '—');

    const net = (m && m.network) || {};
    setText('setNetBadge', net.interface ? (net.interface + ' • ' + (net.link_up ? 'ligado' : 'desligado')) : '—');
    setText('setIp', (net.ip || (m && m.local_ip) || '—') + (net.ip ? '/' + (net.prefix || 0) : ''));
    setText('setPrefix', net.ip ? '/' + (net.prefix || 0) : '—');
    setText('setGateway', net.gateway || '—');
    setText('setDns', (net.dns && net.dns.length) ? net.dns.join(', ') : '—');
    setText('setInterface', net.interface || '—');
    setText('setMac', net.mac || '—');
    setText('setPublicIp', (m && m.public_ip) || '—');
    setText('setDescription', net.description || '—');

    setText('setVersion', sys.version || '1.0');
    setText('setPort', sys.port != null ? String(sys.port) : '—');
    setText('setJwtTtl', sys.jwt_ttl_minutes != null ? (sys.jwt_ttl_minutes + ' minutos') : '—');
    setText('setServerUrl', location.origin);
    setText('setFileRoot', sys.file_root || '—');
  }

  // -------------------------------------------------------------------------
  // Global click handling
  // -------------------------------------------------------------------------

  document.addEventListener('click', function (e) {
    // Header actions
    const actionEl = e.target.closest('[data-action]');
    if (actionEl) {
      const action = actionEl.dataset.action;
      if (action === 'terminal') {
        location.hash = '#terminal';
      } else if (action === 'refresh') {
        refreshMetrics();
        refreshTunnel();
        if (state.route === 'painel' || state.route === 'docker') refreshDocker();
        if (state.route === 'docker' && state.project && state.project.path) inspectProject(state.project.path, true);
        if (state.route === 'metricas') refreshProcesses();
        if (state.route === 'ficheiros') loadFiles(state.filePath || '');
        if (state.route === 'definicoes') loadSystemInfo();
      }
      return;
    }

    // Terminal shortcuts & clear
    const termShortcut = e.target.closest('.term-shortcut');
    if (termShortcut) {
      execTerminalCommand(termShortcut.dataset.cmd || '');
      return;
    }
    if (e.target.closest('#clearTerminal')) {
      if (termOutput) termOutput.innerHTML = '';
      return;
    }

    // Docker action buttons
    const dbtn = e.target.closest('[data-docker-action]');
    if (dbtn) {
      e.preventDefault();
      handleDockerAction(dbtn.dataset.dockerAction, dbtn.dataset.id, dbtn);
      return;
    }

    // Docker project actions / expose
    const projectActionBtn = e.target.closest('[data-project-action]');
    if (projectActionBtn) {
      e.preventDefault();
      const action = projectActionBtn.dataset.projectAction || '';
      if (action === 'up') runProjectUp();
      else runProjectAction(action);
      return;
    }
    const projectExposeBtn = e.target.closest('[data-project-expose]');
    if (projectExposeBtn) {
      e.preventDefault();
      exposeProjectPort(
        projectExposeBtn.dataset.containerId,
        projectExposeBtn.dataset.containerName,
        projectExposeBtn.dataset.port,
        projectExposeBtn
      );
      return;
    }

    // Docker filter pills
    const dPill = e.target.closest('.pill[data-docker-filter]');
    if (dPill) {
      state.dockerFilter = dPill.dataset.dockerFilter || 'all';
      if (state.docker) renderDocker(state.docker);
      return;
    }

    // Tunnel target actions
    const tunnelBtn = e.target.closest('[data-tunnel-action]');
    if (tunnelBtn) {
      e.preventDefault();
      handleTunnelAction(tunnelBtn.dataset.tunnelAction, tunnelBtn.dataset.targetId, tunnelBtn);
      return;
    }

    // Tunnel mode pills
    const tPill = e.target.closest('[data-tunnel-mode]');
    if (tPill) {
      setTunnelMode(tPill.dataset.tunnelMode || 'quick');
      return;
    }

    // Generic pill group active toggling (for any future groups)
    const pill = e.target.closest('.pill');
    if (pill && pill.parentElement && !pill.dataset.dockerFilter) {
      $$('.pill', pill.parentElement).forEach(function (p) { p.classList.remove('active'); });
      pill.classList.add('active');
    }
  });

  byId('dockerSearch').addEventListener('input', function (e) {
    state.dockerSearch = e.target.value;
    if (state.docker) renderDockerTable(state.docker);
  });

  byId('dockerRefresh').addEventListener('click', async function () {
    const btn = byId('dockerRefresh');
    if (btn) btn.disabled = true;
    await refreshDocker();
    if (state.project && state.project.path) await inspectProject(state.project.path, true);
    if (btn) btn.disabled = false;
  });

  const projectPathInput = byId('dockerProjectPath');
  if (projectPathInput) {
    projectPathInput.value = savedProjectPath();
    projectPathInput.addEventListener('keydown', function (e) {
      if (e.key === 'Enter') {
        e.preventDefault();
        inspectProject();
      }
    });
  }
  const projectInspectBtn = byId('dockerProjectInspectBtn');
  if (projectInspectBtn) projectInspectBtn.addEventListener('click', function () { inspectProject(); });
  const projectUpBtn = byId('dockerProjectUpBtn');
  if (projectUpBtn) projectUpBtn.addEventListener('click', runProjectUp);

  // -------------------------------------------------------------------------
  // PWA: instalação no ecrã principal e service worker
  // -------------------------------------------------------------------------

  const installAppBtn = byId('installAppBtn');
  let deferredInstallPrompt = null;
  const isStandalone = (window.matchMedia && window.matchMedia('(display-mode: standalone)').matches)
    || window.navigator.standalone === true;
  const isIOS = /iphone|ipad|ipod/i.test(navigator.userAgent || '');

  function syncInstallButton() {
    if (!installAppBtn) return;
    if (isStandalone) {
      installAppBtn.hidden = true;
      return;
    }
    installAppBtn.hidden = !(deferredInstallPrompt || isIOS);
  }

  window.addEventListener('beforeinstallprompt', function (e) {
    e.preventDefault();
    deferredInstallPrompt = e;
    syncInstallButton();
  });

  window.addEventListener('appinstalled', function () {
    deferredInstallPrompt = null;
    syncInstallButton();
  });

  if (installAppBtn) {
    installAppBtn.addEventListener('click', async function () {
      if (deferredInstallPrompt) {
        const prompt = deferredInstallPrompt;
        deferredInstallPrompt = null;
        syncInstallButton();
        prompt.prompt();
        try { await prompt.userChoice; } catch (_) { /* ignorado */ }
        return;
      }
      if (isIOS) {
        window.alert('No Safari: toque no botão Partilhar (quadrado com seta) e escolha "Adicionar ao Ecrã Principal".');
      }
    });
    syncInstallButton();
  }

  if ('serviceWorker' in navigator) {
    window.addEventListener('load', function () {
      navigator.serviceWorker.register('/sw.js').catch(function () { /* requer HTTPS ou localhost */ });
    });
  }

  // -------------------------------------------------------------------------
  // Boot
  // -------------------------------------------------------------------------

  if (getToken()) {
    state.username = getStoredUser() || '';
    showApp();
  } else {
    showLogin('', false);
  }
})();
