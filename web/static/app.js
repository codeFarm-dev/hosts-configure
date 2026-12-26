(() => {
  const state = {
    hosts: [],
    clients: [],
    credentials: [],
    entries: [],
    logs: [],
    settings: null,
  };

  const $ = (sel) => document.querySelector(sel);
  const esc = (str) =>
    String(str ?? '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));

  let toastTimer = null;
  function showToast(msg, type = 'info') {
    const el = $('#toast');
    el.textContent = msg;
    el.className = `toast ${type}`;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.add('hidden'), 3200);
  }

  const AUTH_TOKEN_KEY = 'hc_auth_token';
  let authMode = 'login'; // 'setup' | 'login'

  function getAuthToken() {
    try { return localStorage.getItem(AUTH_TOKEN_KEY) || ''; } catch { return ''; }
  }
  function setAuthToken(tok) {
    try {
      if (tok) localStorage.setItem(AUTH_TOKEN_KEY, tok);
      else localStorage.removeItem(AUTH_TOKEN_KEY);
    } catch {}
  }

  function showAuthOverlay(mode) {
    authMode = mode;
    const isSetup = mode === 'setup';
    $('#auth-subtitle').textContent = isSetup
      ? '首次启动，请先设置管理密码后才能进入主界面'
      : '请输入管理密码以进入控制台';
    $('#auth-pass-label').textContent = isSetup ? '设置管理密码' : '管理密码';
    $('#auth-confirm-wrap').classList.toggle('hidden', !isSetup);
    $('#auth-confirm').required = isSetup;
    $('#auth-submit').textContent = isSetup ? '设置并进入主界面' : '登录';
    $('#auth-error').classList.add('hidden');
    $('#auth-password').value = '';
    $('#auth-confirm').value = '';
    $('#auth-overlay').classList.remove('hidden');
    setTimeout(() => $('#auth-password').focus(), 50);
  }

  function hideAuthOverlay() {
    $('#auth-overlay').classList.add('hidden');
  }

  async function api(url, opts = {}) {
    const token = getAuthToken();
    const headers = { 'Content-Type': 'application/json', ...(opts.headers || {}) };
    if (token) {
      headers['Authorization'] = `Bearer ${token}`;
    }
    const res = await fetch(url, { ...opts, headers });
    const data = await res.json().catch(() => ({}));
    if (res.status === 401 && !url.startsWith('/api/auth/')) {
      setAuthToken('');
      showAuthOverlay(data.configured === false ? 'setup' : 'login');
      throw new Error(data.error || '请先登录');
    }
    if (!res.ok) {
      throw new Error(data.error || `请求失败 (${res.status})`);
    }
    return data;
  }

  function fmtTime(t) {
    if (!t) return '-';
    const d = new Date(t);
    if (Number.isNaN(d.getTime())) return '-';
    return d.toLocaleString('zh-CN', { hour12: false });
  }

  function openModal(title, html) {
    $('#modal-title').textContent = title;
    $('#modal-body').innerHTML = html;
    $('#modal-backdrop').classList.remove('hidden');
  }

  function closeModal() {
    $('#modal-backdrop').classList.add('hidden');
    $('#modal-body').innerHTML = '';
  }

  // --- Tabs ---
  function activateTab(tab) {
    const btn = document.querySelector(`#nav-tabs .tab[data-tab="${tab}"]`);
    const panel = $(`#tab-${tab}`);
    if (!btn || !panel) return;
    document.querySelectorAll('#nav-tabs .tab').forEach((b) => b.classList.remove('active'));
    document.querySelectorAll('.tab-panel').forEach((p) => p.classList.remove('active'));
    btn.classList.add('active');
    panel.classList.add('active');
    try { localStorage.setItem('hc_active_tab', tab); } catch {}
    if (window.location.hash !== `#${tab}`) {
      history.replaceState(null, '', `#${tab}`);
    }
    if (tab === 'clients') loadClients();
    if (tab === 'public-ip') { Promise.all([loadClients(), loadEntries()]).then(() => renderPublicIP()); }
    if (tab === 'lan-scan') enterLANScanTab();
    if (tab === 'logs') loadLogs();
    if (tab === 'settings') loadSettings();
  }

  document.querySelectorAll('#nav-tabs .tab[data-tab]').forEach((btn) => {
    btn.addEventListener('click', () => activateTab(btn.dataset.tab));
  });

  $('#btn-logout').addEventListener('click', () => {
    setAuthToken('');
    showAuthOverlay('login');
  });

  $('#auth-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const pwd = $('#auth-password').value;
    const confirmPwd = $('#auth-confirm').value;
    const errEl = $('#auth-error');
    errEl.classList.add('hidden');

    if (authMode === 'setup' && pwd !== confirmPwd) {
      errEl.textContent = '两次输入的密码不一致';
      errEl.classList.remove('hidden');
      return;
    }

    try {
      const endpoint = authMode === 'setup' ? '/api/auth/setup' : '/api/auth/login';
      const data = await api(endpoint, {
        method: 'POST',
        body: JSON.stringify({ password: pwd }),
      });
      setAuthToken(data.token);
      hideAuthOverlay();
      showToast(authMode === 'setup' ? '管理密码设置成功' : '登录成功', 'success');
      await loadAll();
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove('hidden');
    }
  });

  // Only close modal via explicit close (×), Cancel, or Confirm buttons — ignore outside backdrop clicks.
  $('#modal-close').addEventListener('click', closeModal);

  // --- Loaders ---
  async function loadAll() {
    await Promise.all([loadCredentials(), loadHosts(), loadClients(), loadEntries(), loadSettings()]);
  }

  async function loadClients() {
    state.clients = await api('/api/clients');
    renderClients();
    renderPublicIP();
  }

  async function loadCredentials() {
    state.credentials = await api('/api/credentials');
    renderCredentials();
  }

  async function loadHosts() {
    state.hosts = await api('/api/hosts');
    renderHosts();
  }

  async function loadEntries() {
    state.entries = await api('/api/entries');
    renderEntries();
    renderPublicIP();
    $('#stat-entries').textContent = state.entries.filter((e) => e.enabled).length;
  }

  async function loadLogs() {
    state.logs = await api('/api/logs?limit=100');
    renderLogs();
  }

  async function loadSettings() {
    const st = await api('/api/settings');
    state.settings = st;
    $('#set-check-enabled').checked = st.check_enabled;
    $('#set-check-interval').value = st.check_interval_seconds;
    $('#set-sync-enabled').checked = st.sync_enabled;
    $('#set-sync-interval').value = st.sync_interval_seconds;
    $('#set-default-incremental').checked = st.default_incremental;
    $('#set-ssh-timeout').value = st.ssh_timeout_seconds;
    $('#set-max-concurrency').value = st.max_concurrency;
  }

  // --- Render Hosts ---
  function renderHosts() {
    const list = state.hosts;
    $('#stat-total').textContent = list.length;
    $('#stat-online').textContent = list.filter((h) => h.status === 'online').length;
    $('#stat-offline').textContent = list.filter((h) => h.status === 'offline').length;

    const tbody = $('#hosts-tbody');
    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="8" class="empty">暂无主机，请先添加凭据后添加主机</td></tr>';
      return;
    }

    tbody.innerHTML = list.map((h) => {
      const statusBadge = h.status === 'online'
        ? `<span class="badge badge-success">在线 ${h.latency_ms}ms</span>`
        : h.status === 'offline'
          ? `<span class="badge badge-danger" title="${esc(h.last_check_error)}">离线</span>`
          : `<span class="badge badge-subtle">未检测</span>`;

      const syncBadge = h.last_sync_status === 'success'
        ? `<span class="badge badge-success">已同步</span>`
        : h.last_sync_status === 'pending'
          ? `<span class="badge badge-warning">待下发</span>`
          : h.last_sync_status === 'skipped'
            ? `<span class="badge badge-info">无变化</span>`
            : h.last_sync_status === 'failed'
              ? `<span class="badge badge-danger" title="${esc(h.last_sync_error)}">失败</span>`
              : `<span class="badge badge-subtle">未同步</span>`;

      const isAgent = h.sync_method === 'agent';
      const tokenLine = h.auth_token
        ? `<div class="subtext mono" title="${esc(h.auth_token)}">Token: ${esc(h.auth_token.slice(0, 12))}...</div>`
        : '';
      const methodBadge = isAgent
        ? `<span class="badge badge-info">客户端</span>${tokenLine}`
        : `<span class="badge badge-subtle">SSH</span><div class="subtext">${esc(h.credential_name || '#' + h.credential_id)}</div>`;

      const modeBadge = h.incremental
        ? `<span class="badge badge-info">增量</span>`
        : `<span class="badge badge-warning">全量</span>`;

      const osBadge = h.os_type === 'windows'
        ? `<span class="badge badge-subtle">Windows</span>`
        : `<span class="badge badge-subtle">Linux</span>`;

      const addrDisplay = isAgent ? esc(h.address) : `${esc(h.address)}:${h.port}`;

      return `
        <tr>
          <td>
            <div><strong>${esc(h.name)}</strong> ${h.enabled ? '' : '<span class="badge badge-subtle">禁用</span>'}</div>
            <div class="subtext">${esc(h.group_name || '默认分组')}</div>
          </td>
          <td class="mono">${addrDisplay}</td>
          <td>${osBadge}</td>
          <td>${methodBadge}</td>
          <td>${modeBadge}</td>
          <td>
            <div>${statusBadge}</div>
            <div class="subtext">${esc(fmtTime(h.last_check_at))}</div>
          </td>
          <td>
            <div>${syncBadge}</div>
            <div class="subtext">${esc(fmtTime(h.last_sync_at))}</div>
          </td>
          <td>
            <div class="actions">
              <button class="btn btn-sm" onclick="window._app.checkHost(${h.id})">检测</button>
              <button class="btn btn-sm btn-primary" onclick="window._app.syncHost(${h.id})">同步</button>
              ${isAgent ? '' : `<button class="btn btn-sm" onclick="window._app.viewRemote(${h.id})">查看</button>`}
              <button class="btn btn-sm" onclick="window._app.editHost(${h.id})">编辑</button>
              <button class="btn btn-sm btn-danger" onclick="window._app.deleteHost(${h.id})">删除</button>
            </div>
          </td>
        </tr>`;
    }).join('');
  }

  // --- Render Clients ---
  function renderClients() {
    const wrap = $('#clients-list');
    if (!state.clients.length) {
      wrap.innerHTML = '<div class="empty">暂无已接入的客户端，请在 Linux 或 Windows 上运行 hosts-agent 并填写本服务地址</div>';
      return;
    }

    wrap.innerHTML = state.clients.map((c) => {
      const onlineBadge = c.online
        ? '<span class="badge badge-success">在线</span>'
        : '<span class="badge badge-danger">离线</span>';
      const osBadge = c.os_type === 'windows'
        ? '<span class="badge badge-subtle">Windows</span>'
        : '<span class="badge badge-subtle">Linux</span>';

      const ifaces = (c.interfaces || []).filter((ni) => ni.ips && ni.ips.length > 0);
      const ifaceRows = ifaces.length
        ? ifaces.map((ni) => {
            const ipActions = ni.ips.map((ip) => `
              <span class="ip-pill">
                ${esc(ip)}
                <button class="btn btn-sm btn-primary" style="padding:1px 6px;font-size:11px"
                  onclick="window._app.addClientEntry(${c.id}, ${esc(JSON.stringify(ni.name))}, ${esc(JSON.stringify(ip))})">+ Hosts</button>
              </span>`).join('');
            return `
              <tr>
                <td class="mono"><strong>${esc(ni.name)}</strong> ${ni.is_up ? '' : '<span class="badge badge-subtle">down</span>'}</td>
                <td class="mono subtext">${esc(ni.mac || '-')}</td>
                <td>${ipActions}</td>
              </tr>`;
          }).join('')
        : '<tr><td colspan="3" class="empty">未上报有效网卡 IP</td></tr>';

      return `
        <div class="client-card">
          <div class="client-card-header">
            <div class="client-title">
              ${onlineBadge}
              <strong>${esc(c.hostname)}</strong>
              ${osBadge}
              <span class="subtext mono">ID: ${esc(c.client_id.slice(0, 12))}</span>
              <span class="subtext">最后上报：${esc(fmtTime(c.last_seen_at))}</span>
            </div>
            <button class="btn btn-sm btn-danger" onclick="window._app.deleteClient(${c.id})">移除</button>
          </div>
          <div class="client-ifaces table-wrap">
            <table>
              <thead>
                <tr>
                  <th style="width:220px">网卡名称</th>
                  <th style="width:170px">MAC 地址</th>
                  <th>IP 地址（点击可编辑并添加到 Hosts 列表）</th>
                </tr>
              </thead>
              <tbody>${ifaceRows}</tbody>
            </table>
          </div>
        </div>`;
    }).join('');
  }

  // --- Render Public IP Binding ---
  function renderPublicIP() {
    const clientsTbody = $('#public-ip-clients-tbody');
    const entriesTbody = $('#public-ip-entries-tbody');
    if (!clientsTbody || !entriesTbody) return;

    const pubEntries = state.entries.filter((e) => e.interface_name === '__public__');
    const byClient = new Map();
    for (const e of pubEntries) {
      if (!byClient.has(e.client_id)) byClient.set(e.client_id, []);
      byClient.get(e.client_id).push(e);
    }

    if (!state.clients.length) {
      clientsTbody.innerHTML = '<tr><td colspan="6" class="empty">暂无已接入客户端</td></tr>';
    } else {
      clientsTbody.innerHTML = state.clients.map((c) => {
        const onlineBadge = c.online
          ? '<span class="badge badge-success">在线</span>'
          : '<span class="badge badge-danger">离线</span>';
        const osBadge = c.os_type === 'windows'
          ? '<span class="badge badge-subtle">Windows</span>'
          : '<span class="badge badge-subtle">Linux</span>';
        const pubIP = c.public_ip
          ? `<span class="mono"><strong>${esc(c.public_ip)}</strong></span>`
          : '<span class="subtext">未上报</span>';
        const pubTime = c.public_ip_updated_at ? fmtTime(c.public_ip_updated_at) : '-';
        const bound = byClient.get(c.client_id) || [];
        const boundHtml = bound.length
          ? bound.map((e) => `<span class="badge badge-info" style="margin-right:4px;margin-bottom:2px">${esc(e.hostnames)}</span>`).join('')
          : '<span class="subtext">未绑定</span>';
        const disabledAttr = c.public_ip ? '' : 'disabled title="该客户端尚未上报公网 IP"';
        return `
          <tr>
            <td>${onlineBadge}</td>
            <td>
              <div><strong>${esc(c.hostname)}</strong> ${osBadge}</div>
              <div class="subtext mono">ID: ${esc(c.client_id.slice(0, 12))}</div>
            </td>
            <td>${pubIP}</td>
            <td class="subtext">${esc(pubTime)}</td>
            <td>${boundHtml}</td>
            <td>
              <button class="btn btn-sm btn-primary" ${disabledAttr}
                onclick="window._app.bindPublicIP(${c.id})">+ 绑定域名</button>
            </td>
          </tr>`;
      }).join('');
    }

    if (!pubEntries.length) {
      entriesTbody.innerHTML = '<tr><td colspan="6" class="empty">暂无已绑定的公网 IP 条目</td></tr>';
    } else {
      const clientMap = new Map(state.clients.map((c) => [c.client_id, c]));
      entriesTbody.innerHTML = pubEntries.map((e) => {
        const c = clientMap.get(e.client_id);
        const cLabel = c ? `${esc(c.hostname)} (${esc(c.os_type)})` : esc(e.client_id.slice(0, 12));
        return `
          <tr>
            <td>${e.enabled ? '<span class="badge badge-success">启用</span>' : '<span class="badge badge-subtle">停用</span>'}</td>
            <td>${cLabel}</td>
            <td class="mono">${esc(e.ip)}</td>
            <td class="mono">${esc(e.hostnames)}</td>
            <td class="text-muted">${esc(e.comment || '-')}</td>
            <td>
              <div class="actions">
                <button class="btn btn-sm" onclick="window._app.editEntry(${e.id})">编辑</button>
                <button class="btn btn-sm btn-danger" onclick="window._app.deleteEntry(${e.id})">删除</button>
              </div>
            </td>
          </tr>`;
      }).join('');
    }
  }

  // --- Render Entries ---
  function renderEntries() {
    const tbody = $('#entries-tbody');
    if (!state.entries.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="empty">暂无 hosts 条目</td></tr>';
      return;
    }
    tbody.innerHTML = state.entries.map((e) => {
      const sourceBadge = e.client_id && e.interface_name === '__public__'
        ? `<span class="badge badge-info">自动跟随 · 公网IP</span>`
        : e.client_id && e.interface_name
          ? `<span class="badge badge-info">自动跟随 · ${esc(e.interface_name)}</span>`
          : `<span class="badge badge-purple">手动添加</span>`;
      return `
      <tr>
        <td>${e.enabled ? '<span class="badge badge-success">启用</span>' : '<span class="badge badge-subtle">停用</span>'}</td>
        <td>${sourceBadge}</td>
        <td class="mono">${esc(e.ip)}</td>
        <td class="mono">${esc(e.hostnames)}</td>
        <td class="text-muted">${esc(e.comment || '-')}</td>
        <td>${e.sort_order}</td>
        <td>
          <div class="actions">
            <button class="btn btn-sm" onclick="window._app.editEntry(${e.id})">编辑</button>
            <button class="btn btn-sm btn-danger" onclick="window._app.deleteEntry(${e.id})">删除</button>
          </div>
        </td>
      </tr>`;
    }).join('');
  }

  // --- Render Credentials ---
  function renderCredentials() {
    const tbody = $('#creds-tbody');
    if (!state.credentials.length) {
      tbody.innerHTML = '<tr><td colspan="6" class="empty">暂无 SSH 凭据</td></tr>';
      return;
    }
    tbody.innerHTML = state.credentials.map((c) => `
      <tr>
        <td><strong>${esc(c.name)}</strong></td>
        <td class="mono">${esc(c.username)}</td>
        <td>${c.auth_type === 'private_key' ? '<span class="badge badge-info">私钥</span>' : '<span class="badge badge-subtle">密码</span>'}</td>
        <td>${c.has_secret ? '<span class="badge badge-success">已加密保存</span>' : '<span class="badge badge-danger">缺失</span>'}</td>
        <td class="text-muted">${esc(c.description || '-')}</td>
        <td>
          <div class="actions">
            <button class="btn btn-sm" onclick="window._app.editCred(${c.id})">编辑</button>
            <button class="btn btn-sm btn-danger" onclick="window._app.deleteCred(${c.id})">删除</button>
          </div>
        </td>
      </tr>`).join('');
  }

  // --- Render Logs ---
  function renderLogs() {
    const tbody = $('#logs-tbody');
    if (!state.logs.length) {
      tbody.innerHTML = '<tr><td colspan="8" class="empty">暂无操作日志</td></tr>';
      return;
    }
    const statusMap = {
      online: ['在线', 'badge-success'],
      offline: ['离线', 'badge-danger'],
      pending: ['待下发', 'badge-warning'],
      success: ['成功', 'badge-success'],
      skipped: ['无变化', 'badge-info'],
      failed: ['失败', 'badge-danger'],
    };
    tbody.innerHTML = state.logs.map((l) => {
      const [label, cls] = statusMap[l.status] || [l.status, 'badge-subtle'];
      const actionLabel = l.action === 'check' ? '检测' : l.action === 'ip-update' ? 'IP变更' : '同步';
      const triggerLabel = l.trigger === 'schedule' ? '定时' : l.trigger === 'client' ? '客户端' : l.trigger === 'agent' ? '客户端' : '手动';
      const mode = l.mode === 'incremental' ? '增量' : l.mode === 'full' ? '全量' : (l.mode || '-');
      return `
        <tr>
          <td class="subtext">${esc(fmtTime(l.created_at))}</td>
          <td>${esc(l.host_name)} <span class="subtext mono">${esc(l.host_address)}</span></td>
          <td>${actionLabel}</td>
          <td>${triggerLabel}</td>
          <td>${esc(mode)}</td>
          <td><span class="badge ${cls}">${esc(label)}</span></td>
          <td class="mono">${l.duration_ms}ms</td>
          <td class="subtext">${esc(l.message)}</td>
        </tr>`;
    }).join('');
  }

  // --- Host Form ---
  function showHostModal(host = null) {
    const isEdit = !!host;
    const defaultInc = state.settings ? state.settings.default_incremental : true;
    const initialMethod = host?.sync_method || (state.credentials.length ? 'ssh' : 'agent');
    const credOptions = state.credentials.map((c) =>
      `<option value="${c.id}" ${host && host.credential_id === c.id ? 'selected' : ''}>${esc(c.name)} (${esc(c.username)})</option>`
    ).join('');
    const clientOptions = state.clients.map((c) =>
      `<option value="${esc(c.client_id)}" ${host && host.client_id === c.client_id ? 'selected' : ''}>${esc(c.hostname)} (${esc(c.client_id.slice(0, 10))})</option>`
    ).join('');

    openModal(isEdit ? '编辑主机' : '添加主机', `
      <form id="host-form">
        <div class="form-grid" style="padding:0">
          <label>
            <span>主机名称 *</span>
            <input type="text" id="hf-name" required value="${esc(host?.name || '')}" placeholder="如：prod-win-01">
          </label>
          <label>
            <span>分组</span>
            <input type="text" id="hf-group" value="${esc(host?.group_name || '')}" placeholder="如：生产环境">
          </label>
          <label>
            <span>IP 或域名 *</span>
            <input type="text" id="hf-addr" required value="${esc(host?.address || '')}" placeholder="192.168.1.10">
            <select id="hf-addr-select" class="hidden"></select>
          </label>
          <label>
            <span>操作系统 *</span>
            <select id="hf-os">
              <option value="linux" ${host?.os_type === 'linux' ? 'selected' : ''}>Linux (/etc/hosts)</option>
              <option value="windows" ${host?.os_type === 'windows' ? 'selected' : ''}>Windows (C:/Windows/System32/drivers/etc/hosts)</option>
            </select>
          </label>
          <label class="span-2">
            <span>下发方式 *</span>
            <select id="hf-method">
              <option value="ssh" ${initialMethod === 'ssh' ? 'selected' : ''}>SSH / SFTP 下发（需凭据和 SSH 端口）</option>
              <option value="agent" ${initialMethod === 'agent' ? 'selected' : ''}>客户端下发（hosts-agent 主动拉取，无需开端口）</option>
            </select>
          </label>
          <label id="hf-port-wrap">
            <span>SSH 端口</span>
            <input type="number" id="hf-port" value="${host?.port || 22}" min="1" max="65535">
          </label>
          <label id="hf-cred-wrap">
            <span>SSH 凭据 *</span>
            <select id="hf-cred">${credOptions || '<option value="0">暂无 SSH 凭据</option>'}</select>
          </label>
          <label class="span-2 hidden" id="hf-client-wrap">
            <span>绑定客户端（自动下发 hosts 给该客户端）</span>
            <select id="hf-client">${clientOptions || '<option value="">暂无已上报客户端</option>'}</select>
          </label>
          ${host?.auth_token ? `
          <label class="span-2">
            <span>绑定授权 Token</span>
            <div style="display:flex;gap:8px">
              <input type="text" class="mono" value="${esc(host.auth_token)}" readonly>
              <button type="button" class="btn btn-sm" id="hf-copy-token">复制</button>
            </div>
          </label>` : ''}
          <label class="span-2">
            <span>自定义 hosts 路径（留空使用系统默认路径）</span>
            <input type="text" id="hf-path" value="${esc(host?.hosts_path || '')}" placeholder="留空自动使用 /etc/hosts 或 C:/Windows/System32/drivers/etc/hosts">
          </label>
          <label class="checkbox-row span-2">
            <input type="checkbox" id="hf-incremental" ${(isEdit ? host.incremental : defaultInc) ? 'checked' : ''}>
            <span>增量同步（仅替换托管标记块，保留主机原有 hosts 条目）</span>
          </label>
          <label class="checkbox-row">
            <input type="checkbox" id="hf-flush" ${(isEdit ? host.flush_dns : true) ? 'checked' : ''}>
            <span>同步后刷新 DNS 缓存</span>
          </label>
          <label class="checkbox-row">
            <input type="checkbox" id="hf-enabled" ${(isEdit ? host.enabled : true) ? 'checked' : ''}>
            <span>启用此主机</span>
          </label>
        </div>
        <div class="form-actions" style="padding:16px 0 0">
          <button type="button" class="btn" id="hf-cancel">取消</button>
          <button type="submit" class="btn btn-primary">${isEdit ? '保存' : '添加'}</button>
        </div>
      </form>
    `);

    const populateAgentIPs = () => {
      const sel = $('#hf-addr-select');
      const cid = $('#hf-client').value;
      const client = state.clients.find((c) => c.client_id === cid);
      const opts = [];
      const seen = new Set();
      if (client && Array.isArray(client.interfaces)) {
        client.interfaces.forEach((ni) => {
          (ni.ips || []).forEach((ip) => {
            if (!seen.has(ip)) {
              seen.add(ip);
              opts.push({ ip, label: `${ip} (${ni.name})` });
            }
          });
        });
      }
      if (host?.address && !seen.has(host.address)) {
        opts.unshift({ ip: host.address, label: `${host.address} (当前值)` });
      }
      if (!opts.length) {
        sel.innerHTML = '<option value="">该客户端暂无上报 IP</option>';
      } else {
        sel.innerHTML = opts.map((o) =>
          `<option value="${esc(o.ip)}" ${host?.address === o.ip ? 'selected' : ''}>${esc(o.label)}</option>`
        ).join('');
      }
    };

    const syncMethodUI = () => {
      const isAgent = $('#hf-method').value === 'agent';
      $('#hf-addr').classList.toggle('hidden', isAgent);
      $('#hf-addr').required = !isAgent;
      $('#hf-addr-select').classList.toggle('hidden', !isAgent);
      $('#hf-addr-select').required = isAgent;
      $('#hf-port-wrap').classList.toggle('hidden', isAgent);
      $('#hf-cred-wrap').classList.toggle('hidden', isAgent);
      $('#hf-client-wrap').classList.toggle('hidden', !isAgent);
      if (isAgent) populateAgentIPs();
    };
    syncMethodUI();
    $('#hf-method').addEventListener('change', syncMethodUI);
    $('#hf-client').addEventListener('change', populateAgentIPs);
    $('#hf-cancel').addEventListener('click', closeModal);
    const copyTokBtn = $('#hf-copy-token');
    if (copyTokBtn) {
      copyTokBtn.addEventListener('click', () => copyText(host.auth_token, '已复制授权 Token'));
    }
    $('#host-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      const method = $('#hf-method').value;
      const addr = method === 'agent' ? $('#hf-addr-select').value.trim() : $('#hf-addr').value.trim();
      const payload = {
        name: $('#hf-name').value.trim(),
        group_name: $('#hf-group').value.trim(),
        address: addr,
        port: Number($('#hf-port').value) || 22,
        os_type: $('#hf-os').value,
        sync_method: method,
        client_id: method === 'agent' ? $('#hf-client').value : '',
        credential_id: method === 'ssh' ? Number($('#hf-cred').value) : 0,
        hosts_path: $('#hf-path').value.trim(),
        incremental: $('#hf-incremental').checked,
        flush_dns: $('#hf-flush').checked,
        enabled: $('#hf-enabled').checked,
      };
      if (!payload.address) {
        showToast(method === 'agent' ? '请选择客户端上报的 IP' : '请填写 IP 或域名', 'error');
        return;
      }
      if (method === 'ssh' && !payload.credential_id) {
        showToast('SSH 下发方式必须选择凭据（或切换为客户端下发）', 'error');
        return;
      }
      try {
        if (isEdit) {
          await api(`/api/hosts/${host.id}`, { method: 'PUT', body: JSON.stringify(payload) });
          showToast('主机已更新', 'success');
        } else {
          await api('/api/hosts', { method: 'POST', body: JSON.stringify(payload) });
          showToast('主机已添加', 'success');
        }
        closeModal();
        loadHosts();
      } catch (err) {
        showToast(err.message, 'error');
      }
    });
  }

  // --- Credential Form ---
  function showCredModal(cred = null) {
    const isEdit = !!cred;
    openModal(isEdit ? '编辑 SSH 凭据' : '添加 SSH 凭据', `
      <form id="cred-form">
        <div class="form-grid" style="padding:0">
          <label>
            <span>凭据名称 *</span>
            <input type="text" id="cf-name" required value="${esc(cred?.name || '')}" placeholder="如：linux-root-key">
          </label>
          <label>
            <span>SSH 用户名 *</span>
            <input type="text" id="cf-user" required value="${esc(cred?.username || '')}" placeholder="root / Administrator">
          </label>
          <label class="span-2">
            <span>认证方式</span>
            <select id="cf-auth">
              <option value="password" ${cred?.auth_type === 'password' ? 'selected' : ''}>密码</option>
              <option value="private_key" ${cred?.auth_type === 'private_key' ? 'selected' : ''}>SSH 私钥</option>
            </select>
          </label>
          <label class="span-2" id="cf-secret-wrap">
            <span id="cf-secret-label">${isEdit ? '密码（留空保持不变）' : '密码 *'}</span>
            <input type="password" id="cf-secret-pwd" ${isEdit ? '' : 'required'}>
            <textarea id="cf-secret-key" class="hidden" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"></textarea>
          </label>
          <label class="span-2 hidden" id="cf-passphrase-wrap">
            <span>私钥口令（Passphrase，可选${isEdit ? '，留空保持不变' : ''}）</span>
            <input type="password" id="cf-passphrase">
          </label>
          <label class="span-2">
            <span>备注</span>
            <input type="text" id="cf-desc" value="${esc(cred?.description || '')}">
          </label>
        </div>
        <div class="form-actions" style="padding:16px 0 0">
          <button type="button" class="btn" id="cf-cancel">取消</button>
          <button type="submit" class="btn btn-primary">${isEdit ? '保存' : '添加'}</button>
        </div>
      </form>
    `);

    const syncAuthUI = () => {
      const isKey = $('#cf-auth').value === 'private_key';
      $('#cf-secret-pwd').classList.toggle('hidden', isKey);
      $('#cf-secret-key').classList.toggle('hidden', !isKey);
      $('#cf-passphrase-wrap').classList.toggle('hidden', !isKey);
      $('#cf-secret-pwd').required = !isKey && !isEdit;
      $('#cf-secret-key').required = isKey && !isEdit;
      $('#cf-secret-label').textContent = isKey
        ? (isEdit ? 'SSH 私钥（留空保持不变）' : 'SSH 私钥 *')
        : (isEdit ? '密码（留空保持不变）' : '密码 *');
    };
    syncAuthUI();
    $('#cf-auth').addEventListener('change', syncAuthUI);
    $('#cf-cancel').addEventListener('click', closeModal);

    $('#cred-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      const authType = $('#cf-auth').value;
      const payload = {
        name: $('#cf-name').value.trim(),
        username: $('#cf-user').value.trim(),
        auth_type: authType,
        secret: authType === 'private_key' ? $('#cf-secret-key').value : $('#cf-secret-pwd').value,
        passphrase: $('#cf-passphrase').value,
        description: $('#cf-desc').value.trim(),
      };
      try {
        if (isEdit) {
          await api(`/api/credentials/${cred.id}`, { method: 'PUT', body: JSON.stringify(payload) });
          showToast('凭据已更新', 'success');
        } else {
          await api('/api/credentials', { method: 'POST', body: JSON.stringify(payload) });
          showToast('凭据已添加', 'success');
        }
        closeModal();
        loadCredentials();
        loadHosts();
      } catch (err) {
        showToast(err.message, 'error');
      }
    });
  }

  // --- Entry Form ---
  function showEntryModal(entry = null) {
    const isEdit = !!entry;
    openModal(isEdit ? '编辑 Hosts 条目' : '添加 Hosts 条目', `
      <form id="entry-form">
        <div class="form-grid" style="padding:0">
          <label>
            <span>IP 地址 *</span>
            <input type="text" id="ef-ip" required value="${esc(entry?.ip || '')}" placeholder="10.0.0.10">
          </label>
          <label>
            <span>排序</span>
            <input type="number" id="ef-order" value="${entry?.sort_order ?? 0}">
          </label>
          <label class="span-2">
            <span>主机名 / 域名（多个用空格分隔）*</span>
            <input type="text" id="ef-names" required value="${esc(entry?.hostnames || '')}" placeholder="api.internal api">
          </label>
          <label class="span-2">
            <span>备注</span>
            <input type="text" id="ef-comment" value="${esc(entry?.comment || '')}">
          </label>
          <label class="checkbox-row span-2">
            <input type="checkbox" id="ef-enabled" ${(isEdit ? entry.enabled : true) ? 'checked' : ''}>
            <span>启用此条目</span>
          </label>
        </div>
        <div class="form-actions" style="padding:16px 0 0">
          <button type="button" class="btn" id="ef-cancel">取消</button>
          <button type="submit" class="btn btn-primary">${isEdit ? '保存' : '添加'}</button>
        </div>
      </form>
    `);

    $('#ef-cancel').addEventListener('click', closeModal);
    $('#entry-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      const payload = {
        ip: $('#ef-ip').value.trim(),
        hostnames: $('#ef-names').value.trim(),
        comment: $('#ef-comment').value.trim(),
        sort_order: Number($('#ef-order').value) || 0,
        enabled: $('#ef-enabled').checked,
      };
      try {
        if (isEdit) {
          await api(`/api/entries/${entry.id}`, { method: 'PUT', body: JSON.stringify(payload) });
          showToast('条目已更新', 'success');
        } else {
          await api('/api/entries', { method: 'POST', body: JSON.stringify(payload) });
          showToast('条目已添加', 'success');
        }
        closeModal();
        loadEntries();
      } catch (err) {
        showToast(err.message, 'error');
      }
    });
  }

  // --- Wire buttons ---
  $('#btn-add-host').addEventListener('click', () => showHostModal());
  $('#btn-gen-token').addEventListener('click', () => showTokensModal());
  $('#btn-add-cred').addEventListener('click', () => showCredModal());

  async function showTokensModal(latestToken = null) {
    let tokens = [];
    try {
      tokens = await api('/api/tokens');
    } catch (err) {
      showToast(err.message, 'error');
      return;
    }

    const latestHtml = latestToken ? `
      <div style="background:#eff6ff;border:1px solid #bfdbfe;border-radius:8px;padding:12px;margin-bottom:14px">
        <div class="subtext" style="margin-bottom:6px;color:#1d4ed8"><strong>已生成新的一次性 Token（使用一次并绑定主机后自动失效）：</strong></div>
        <div style="display:flex;gap:8px;align-items:center">
          <input type="text" class="mono" id="new-token-val" value="${esc(latestToken.token)}" readonly>
          <button class="btn btn-primary btn-sm" id="btn-copy-new-token">复制</button>
        </div>
      </div>` : '';

    const rowsHtml = tokens.length ? tokens.map((t) => `
      <tr>
        <td class="mono">${esc(t.token)}</td>
        <td>${t.used ? `<span class="badge badge-warning">已使用</span><div class="subtext">${esc(t.bound_hostname || t.bound_client_id.slice(0, 10))}</div>` : '<span class="badge badge-success">未使用</span>'}</td>
        <td class="subtext">${esc(t.note || '-')}</td>
        <td>
          <div class="actions">
            <button class="btn btn-sm" onclick="window._app.copyToken(${esc(JSON.stringify(t.token))})">复制</button>
            <button class="btn btn-sm btn-danger" onclick="window._app.deleteToken(${t.id})">删除</button>
          </div>
        </td>
      </tr>`).join('') : '<tr><td colspan="4" class="empty">暂无 Token，请点击上方按钮生成</td></tr>';

    openModal('一次性授权 Token 管理', `
      ${latestHtml}
      <form id="gen-token-form" style="display:flex;gap:8px;margin-bottom:14px">
        <input type="text" id="token-note" placeholder="备注（可选，例如：办公电脑-张三）">
        <button type="submit" class="btn btn-primary">生成新 Token</button>
      </form>
      <div class="table-wrap" style="border:1px solid var(--border);border-radius:8px">
        <table>
          <thead>
            <tr>
              <th>Token</th>
              <th>状态 / 绑定主机</th>
              <th>备注</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>${rowsHtml}</tbody>
        </table>
      </div>
    `);

    const copyBtn = $('#btn-copy-new-token');
    if (copyBtn) {
      copyBtn.addEventListener('click', () => copyText(latestToken.token, '已复制 Token'));
    }
    $('#gen-token-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      try {
        const tok = await api('/api/tokens', {
          method: 'POST',
          body: JSON.stringify({ note: $('#token-note').value.trim() }),
        });
        showToast('已生成新的一次性 Token', 'success');
        showTokensModal(tok);
      } catch (err) {
        showToast(err.message, 'error');
      }
    });
  }
  $('#btn-add-entry').addEventListener('click', () => showEntryModal());
  $('#btn-refresh-logs').addEventListener('click', loadLogs);
  $('#btn-refresh-clients').addEventListener('click', loadClients);

  async function detectBrowserPlatform() {
    let os = 'windows';
    let arch = 'amd64';
    try {
      if (navigator.userAgentData && navigator.userAgentData.getHighEntropyValues) {
        const info = await navigator.userAgentData.getHighEntropyValues(['platform', 'architecture']);
        const p = (info.platform || '').toLowerCase();
        const a = (info.architecture || '').toLowerCase();
        if (p.includes('linux')) os = 'linux';
        else if (p.includes('win')) os = 'windows';
        if (a.includes('arm')) arch = 'arm64';
        else if (a.includes('x86') || a.includes('64')) arch = 'amd64';
        return { os, arch };
      }
    } catch {
      // Fall back to UA sniffing below.
    }
    const ua = (navigator.userAgent || '').toLowerCase();
    const plat = (navigator.platform || '').toLowerCase();
    if (ua.includes('linux') || plat.includes('linux')) os = 'linux';
    else if (ua.includes('win') || plat.includes('win')) os = 'windows';
    if (ua.includes('aarch64') || ua.includes('arm64')) arch = 'arm64';
    return { os, arch };
  }

  async function triggerClientDownload() {
    const { os, arch } = await detectBrowserPlatform();
    const label = `${os === 'windows' ? 'Windows' : 'Linux'} ${arch}`;
    showToast(`已检测到当前系统：${label}，正在开始下载...`, 'success');
    const url = `/api/client/download?os=${encodeURIComponent(os)}&arch=${encodeURIComponent(arch)}`;
    const a = document.createElement('a');
    a.href = url;
    a.style.display = 'none';
    document.body.appendChild(a);
    a.click();
    a.remove();
  }

  const btnDownloadClient = $('#btn-download-client');
  if (btnDownloadClient) btnDownloadClient.addEventListener('click', triggerClientDownload);
  const btnDownloadClientInline = $('#btn-download-client-inline');
  if (btnDownloadClientInline) btnDownloadClientInline.addEventListener('click', triggerClientDownload);

  function initClientGuide() {
    const origin = window.location.origin;
    const cmdEl = $('#agent-linux-cmd');
    if (cmdEl && origin && origin.startsWith('http')) {
      cmdEl.textContent = `./hosts-agent -install -server ${origin} -token <你的Token>`;
    }
    const fgEl = $('#agent-linux-fg-cmd');
    if (fgEl && origin && origin.startsWith('http')) {
      fgEl.textContent = `./hosts-agent -server ${origin} -token <你的Token>`;
    }
    detectBrowserPlatform().then(({ os, arch }) => {
      const label = `${os === 'windows' ? 'Windows' : 'Linux'} ${arch}`;
      if (btnDownloadClient) btnDownloadClient.textContent = `下载客户端 (${label})`;
      if (btnDownloadClientInline) btnDownloadClientInline.textContent = `下载当前系统客户端 (${label})`;
      const hint = $('#client-download-hint');
      if (hint) {
        hint.innerHTML = `已检测到当前系统：<strong>${esc(label)}</strong>。点击「下载客户端」将直接从 GitHub Release 下载（自动优选加速节点），或从右侧选择其他平台。`;
      }
    });
  }
  initClientGuide();
  const btnRefreshPubIP = $('#btn-refresh-public-ip');
  if (btnRefreshPubIP) {
    btnRefreshPubIP.addEventListener('click', () => Promise.all([loadClients(), loadEntries()]));
  }
  $('#btn-start-scan').addEventListener('click', () => startLANScan(true));

  // --- LAN Scan (Async Streaming Polling) ---
  let scanPollTimer = null;
  let scanState = null;

  function stopScanPoll() {
    if (scanPollTimer) {
      clearInterval(scanPollTimer);
      scanPollTimer = null;
    }
  }

  function startScanPoll() {
    stopScanPoll();
    scanPollTimer = setInterval(async () => {
      try {
        const snap = await api('/api/scan/status');
        scanState = snap;
        renderLANScan();
        if (snap.status !== 'running') {
          stopScanPoll();
        }
      } catch {
        stopScanPoll();
      }
    }, 800);
  }

  async function enterLANScanTab() {
    try {
      const snap = await api('/api/scan/status');
      scanState = snap;
      renderLANScan();
      if (snap.status === 'running') {
        startScanPoll();
      } else {
        stopScanPoll();
      }
    } catch (err) {
      showToast(err.message, 'error');
    }
  }

  async function startLANScan(manual = false) {
    const btn = $('#btn-start-scan');
    btn.disabled = true;
    $('#scan-status-badge').className = 'badge badge-warning';
    $('#scan-status-badge').textContent = '下发中...';
    if (manual) {
      showToast('已向所有在线客户端异步下发局域网扫描任务');
    }
    try {
      const snap = await api('/api/scan/start', { method: 'POST' });
      scanState = snap;
      renderLANScan();
      if (snap.status === 'running') {
        startScanPoll();
      }
    } catch (err) {
      showToast(err.message, 'error');
      $('#scan-status-badge').className = 'badge badge-danger';
      $('#scan-status-badge').textContent = '启动失败';
    } finally {
      btn.disabled = false;
    }
  }

  function renderLANScan() {
    const badge = $('#scan-status-badge');
    const bar = $('#scan-clients-bar');
    const listWrap = $('#scan-subnets-list');
    const snap = scanState;
    if (!snap) return;

    const clients = snap.clients || [];
    const doneClients = clients.filter((c) => c.status === 'done' || c.status === 'error').length;
    if (snap.status === 'running') {
      badge.className = 'badge badge-warning';
      badge.textContent = `扫描中 ${doneClients}/${clients.length} 客户端 · 已发现 ${snap.total_devices || 0} 台`;
    } else if (snap.status === 'done') {
      badge.className = 'badge badge-success';
      const fin = snap.finished_at ? ` · 结束于 ${fmtTime(snap.finished_at)}` : '';
      badge.textContent = `扫描完成 · 共 ${snap.total_devices || 0} 台设备${fin}`;
    } else {
      badge.className = 'badge badge-subtle';
      badge.textContent = '未开始';
    }

    if (!clients.length) {
      bar.innerHTML = '<span class="subtext">暂无扫描记录，点击右上角「重新扫描」向在线客户端发起扫描</span>';
    } else {
      const pills = clients.map((c) => {
        let cls = 'badge-subtle';
        let label = '等待响应';
        if (c.status === 'scanning') {
          cls = 'badge-warning';
          label = `扫描中 ${c.done_subnets}/${c.total_subnets || '?'}`;
        } else if (c.status === 'done') {
          cls = 'badge-success';
          label = `完成 ${(c.duration_ms / 1000).toFixed(1)}s`;
        } else if (c.status === 'error') {
          cls = 'badge-danger';
          label = `异常`;
        }
        return `<span class="scan-client-pill" title="${esc(c.error || '')}"><strong>${esc(c.hostname)}</strong> <span class="badge ${cls}">${esc(label)}</span></span>`;
      }).join('');
      const hiddenNote = snap.hidden_single_ips > 0
        ? `<span class="subtext" style="margin-left:auto">已自动隐藏 ${snap.hidden_single_ips} 个仅含 1 个 IP 的网段</span>`
        : '';
      bar.innerHTML = pills + hiddenNote;
    }

    const subnets = snap.subnets || [];
    if (!subnets.length) {
      if (snap.status === 'running') {
        listWrap.innerHTML = '<div class="empty">正在异步扫描所有客户端网段，结果返回后将立即显示...</div>';
      } else if (snap.hidden_single_ips > 0) {
        listWrap.innerHTML = `<div class="empty">扫描完成，未发现包含多个 IP 的局域网网段（已隐藏 ${snap.hidden_single_ips} 个单 IP 网段）</div>`;
      } else {
        listWrap.innerHTML = '<div class="empty">暂无扫描结果</div>';
      }
      return;
    }

    listWrap.innerHTML = subnets.map((sub) => {
      const devs = sub.devices || [];
      const namedCount = devs.filter((d) => d.hostname).length;
      const scannedBy = (sub.scanned_by || []).join(', ');
      const rows = devs.map((d) => {
        const hostDisplay = d.hostname
          ? `<span class="mono">${esc(d.hostname)}</span>`
          : '<span class="text-muted">-</span>';
        const srcBadge = d.source === 'local'
          ? '<span class="badge badge-info">本机</span>'
          : d.source === 'ptr'
            ? '<span class="badge badge-success">PTR</span>'
            : d.source === 'nbns'
              ? '<span class="badge badge-purple">NBNS</span>'
              : d.source === 'arp'
                ? '<span class="badge badge-subtle">ARP</span>'
                : '<span class="badge badge-subtle">Ping</span>';
        const foundBy = (d.found_by || []).join(', ');
        const addBtn = `<button class="btn btn-sm btn-primary" onclick="window._app.addScanEntry(${esc(JSON.stringify(d.ip))}, ${esc(JSON.stringify(d.hostname || ''))}, ${esc(JSON.stringify(sub.subnet))})">+ Hosts</button>`;
        return `
          <tr>
            <td class="mono"><strong>${esc(d.ip)}</strong></td>
            <td>${hostDisplay}</td>
            <td class="mono subtext">${esc(d.mac || '-')}</td>
            <td>${srcBadge}</td>
            <td class="subtext">${d.ping_ok ? 'YES' : '-'}</td>
            <td class="subtext">${esc(foundBy)}</td>
            <td>${addBtn}</td>
          </tr>`;
      }).join('');

      return `
        <div class="client-card">
          <div class="client-card-header">
            <div class="client-title">
              <strong class="mono">${esc(sub.subnet)}</strong>
              <span class="badge badge-info">${devs.length} 个设备</span>
              <span class="badge badge-success">已解析主机名 ${namedCount}</span>
              <span class="subtext">来源客户端：${esc(scannedBy || '-')}</span>
            </div>
          </div>
          <div class="client-ifaces table-wrap">
            <table>
              <thead>
                <tr>
                  <th style="width:150px">IP 地址</th>
                  <th>主机名</th>
                  <th style="width:160px">MAC 地址</th>
                  <th style="width:80px">来源</th>
                  <th style="width:64px">Ping</th>
                  <th style="width:150px">发现客户端</th>
                  <th style="width:90px">操作</th>
                </tr>
              </thead>
              <tbody>${rows}</tbody>
            </table>
          </div>
        </div>`;
    }).join('');
  }

  async function copyText(text, msg = '已复制到剪贴板') {
    try {
      await navigator.clipboard.writeText(text);
      showToast(msg, 'success');
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      ta.remove();
      showToast(msg, 'success');
    }
  }

  document.querySelectorAll('.copy-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const target = document.getElementById(btn.dataset.copyTarget);
      if (target) copyText(target.textContent.trim());
    });
  });

  $('#btn-copy-win-all').addEventListener('click', () => {
    const script = [
      "Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0",
      "Start-Service sshd",
      "Set-Service -Name sshd -StartupType 'Automatic'",
      "if (!(Get-NetFirewallRule -Name 'OpenSSH-Server-In-TCP' -ErrorAction SilentlyContinue)) {",
      "  New-NetFirewallRule -Name 'OpenSSH-Server-In-TCP' -DisplayName 'OpenSSH Server (sshd)' -Enabled True -Direction Inbound -Protocol TCP -Action Allow -LocalPort 22",
      "} else {",
      "  Enable-NetFirewallRule -Name 'OpenSSH-Server-In-TCP'",
      "}",
      "Get-Service sshd",
    ].join('\n');
    copyText(script, '已复制一键安装脚本（管理员 PowerShell 执行）');
  });

  $('#btn-check-all').addEventListener('click', async () => {
    showToast('正在检测全部启用主机...');
    try {
      const results = await api('/api/hosts/check-all', { method: 'POST' });
      const online = results.filter((r) => r.status === 'online').length;
      showToast(`检测完成：在线 ${online} / ${results.length}`, 'success');
      loadHosts();
    } catch (err) {
      showToast(err.message, 'error');
    }
  });

  $('#btn-sync-all').addEventListener('click', async () => {
    showToast('正在同步全部启用主机...');
    try {
      const results = await api('/api/hosts/sync-all', { method: 'POST' });
      const ok = results.filter((r) => r.status === 'success' || r.status === 'skipped').length;
      showToast(`同步完成：成功/无变化 ${ok} / ${results.length}`, 'success');
      loadHosts();
    } catch (err) {
      showToast(err.message, 'error');
    }
  });

  $('#btn-preview-block').addEventListener('click', async () => {
    try {
      const data = await api('/api/entries/preview');
      openModal('托管块预览（增量模式会替换此区间）', `<pre class="pre-box">${esc(data.block)}</pre>`);
    } catch (err) {
      showToast(err.message, 'error');
    }
  });

  $('#settings-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const payload = {
      check_enabled: $('#set-check-enabled').checked,
      check_interval_seconds: Number($('#set-check-interval').value),
      sync_enabled: $('#set-sync-enabled').checked,
      sync_interval_seconds: Number($('#set-sync-interval').value),
      default_incremental: $('#set-default-incremental').checked,
      ssh_timeout_seconds: Number($('#set-ssh-timeout').value),
      max_concurrency: Number($('#set-max-concurrency').value),
    };
    try {
      await api('/api/settings', { method: 'PUT', body: JSON.stringify(payload) });
      state.settings = payload;
      showToast('设置已保存并立即生效', 'success');
    } catch (err) {
      showToast(err.message, 'error');
    }
  });

  // Expose row action handlers
  window._app = {
    async checkHost(id) {
      try {
        const res = await api(`/api/hosts/${id}/check`, { method: 'POST' });
        showToast(`${res.host_name}: ${res.message}`, res.status === 'online' ? 'success' : 'error');
        loadHosts();
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
    async syncHost(id) {
      try {
        const res = await api(`/api/hosts/${id}/sync`, { method: 'POST' });
        showToast(`${res.host_name}: ${res.message}`, res.status === 'failed' ? 'error' : 'success');
        loadHosts();
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
    async viewRemote(id) {
      try {
        const data = await api(`/api/hosts/${id}/remote-hosts`);
        openModal(`远端 hosts (${data.path})`, `<pre class="pre-box">${esc(data.content)}</pre>`);
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
    async editHost(id) {
      const h = state.hosts.find((x) => x.id === id);
      if (!h) return;
      try {
        state.clients = await api('/api/clients');
      } catch {
        // Keep cached clients list if refresh fails.
      }
      showHostModal(h);
    },
    async deleteHost(id) {
      if (!confirm('确定删除该主机？')) return;
      try {
        await api(`/api/hosts/${id}`, { method: 'DELETE' });
        showToast('主机已删除', 'success');
        loadHosts();
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
    editCred(id) {
      const c = state.credentials.find((x) => x.id === id);
      if (c) showCredModal(c);
    },
    async deleteCred(id) {
      if (!confirm('确定删除该凭据？')) return;
      try {
        await api(`/api/credentials/${id}`, { method: 'DELETE' });
        showToast('凭据已删除', 'success');
        loadCredentials();
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
    addScanEntry(ip, hostname, subnet) {
      openModal(`添加到 Hosts 同步列表（${ip}）`, `
        <form id="scan-entry-form">
          <div class="form-grid" style="padding:0">
            <label>
              <span>IP 地址 *</span>
              <input type="text" id="sef-ip" required value="${esc(ip)}">
            </label>
            <label>
              <span>所属网段</span>
              <input type="text" value="${esc(subnet)}" disabled>
            </label>
            <label class="span-2">
              <span>主机名 / 域名（多个用空格分隔）*</span>
              <input type="text" id="sef-hostnames" required value="${esc(hostname)}" placeholder="请输入主机名或域名">
            </label>
            <label class="span-2">
              <span>备注</span>
              <input type="text" id="sef-comment" value="scan:${esc(subnet)}">
            </label>
          </div>
          <div class="form-actions" style="padding:16px 0 0">
            <button type="button" class="btn" id="sef-cancel">取消</button>
            <button type="submit" class="btn btn-primary">添加到 Hosts</button>
          </div>
        </form>
      `);
      $('#sef-cancel').addEventListener('click', closeModal);
      $('#scan-entry-form').addEventListener('submit', async (e) => {
        e.preventDefault();
        try {
          await api('/api/entries', {
            method: 'POST',
            body: JSON.stringify({
              ip: $('#sef-ip').value.trim(),
              hostnames: $('#sef-hostnames').value.trim(),
              comment: $('#sef-comment').value.trim(),
              enabled: true,
            }),
          });
          showToast('已添加到 Hosts 同步列表', 'success');
          closeModal();
          loadEntries();
        } catch (err) {
          showToast(err.message, 'error');
        }
      });
    },
    bindPublicIP(clientId) {
      const c = state.clients.find((x) => x.id === clientId);
      if (!c) return;
      if (!c.public_ip) {
        showToast('该客户端尚未上报公网 IP', 'error');
        return;
      }
      openModal(`绑定公网 IP 到 Hosts（${c.hostname}）`, `
        <form id="public-ip-bind-form">
          <p class="hint" style="margin:-16px -18px 12px;padding:10px 18px">提交后将绑定客户端 <strong>${esc(c.hostname)}</strong> 的公网 IP <code>${esc(c.public_ip)}</code>。后续该客户端公网 IP 变更时，Hosts 列表中的 IP 会自动更新。</p>
          <div class="form-grid" style="padding:0">
            <label>
              <span>公网 IP *</span>
              <input type="text" id="pbf-ip" required value="${esc(c.public_ip)}">
            </label>
            <label>
              <span>绑定来源</span>
              <input type="text" value="公网IP（自动跟随）" disabled>
            </label>
            <label class="span-2">
              <span>域名（多个用空格分隔）*</span>
              <input type="text" id="pbf-hostnames" required placeholder="例如：home.example.com" value="">
            </label>
            <label class="span-2">
              <span>备注</span>
              <input type="text" id="pbf-comment" value="public-ip:${esc(c.hostname)}">
            </label>
          </div>
          <div class="form-actions" style="padding:16px 0 0">
            <button type="button" class="btn" id="pbf-cancel">取消</button>
            <button type="submit" class="btn btn-primary">添加到 Hosts</button>
          </div>
        </form>
      `);
      $('#pbf-cancel').addEventListener('click', closeModal);
      $('#public-ip-bind-form').addEventListener('submit', async (e) => {
        e.preventDefault();
        try {
          await api(`/api/clients/${clientId}/bind-public-ip`, {
            method: 'POST',
            body: JSON.stringify({
              ip: $('#pbf-ip').value.trim(),
              hostnames: $('#pbf-hostnames').value.trim(),
              comment: $('#pbf-comment').value.trim(),
            }),
          });
          showToast('已绑定公网 IP 到 Hosts 同步列表', 'success');
          closeModal();
          await loadEntries();
        } catch (err) {
          showToast(err.message, 'error');
        }
      });
    },
    addClientEntry(clientId, ifaceName, ip) {
      const c = state.clients.find((x) => x.id === clientId);
      if (!c) return;
      openModal(`添加到 Hosts 同步列表（${c.hostname} / ${ifaceName}）`, `
        <form id="client-entry-form">
          <p class="hint" style="margin:-16px -18px 12px;padding:10px 18px">提交后将绑定客户端 <strong>${esc(c.hostname)}</strong> 的网卡 <code>${esc(ifaceName)}</code>。后续该网卡 IP 变更时，Hosts 列表中的 IP 会自动更新。</p>
          <div class="form-grid" style="padding:0">
            <label>
              <span>IP 地址（可编辑）*</span>
              <input type="text" id="cef-ip" required value="${esc(ip)}">
            </label>
            <label>
              <span>绑定网卡</span>
              <input type="text" value="${esc(ifaceName)}" disabled>
            </label>
            <label class="span-2">
              <span>主机名 / 域名（可编辑，多个用空格分隔）*</span>
              <input type="text" id="cef-hostnames" required value="${esc(c.hostname)}">
            </label>
            <label class="span-2">
              <span>备注</span>
              <input type="text" id="cef-comment" value="client:${esc(c.hostname)}/${esc(ifaceName)}">
            </label>
          </div>
          <div class="form-actions" style="padding:16px 0 0">
            <button type="button" class="btn" id="cef-cancel">取消</button>
            <button type="submit" class="btn btn-primary">添加到 Hosts</button>
          </div>
        </form>
      `);
      $('#cef-cancel').addEventListener('click', closeModal);
      $('#client-entry-form').addEventListener('submit', async (e) => {
        e.preventDefault();
        try {
          await api(`/api/clients/${clientId}/add-entry`, {
            method: 'POST',
            body: JSON.stringify({
              interface_name: ifaceName,
              ip: $('#cef-ip').value.trim(),
              hostnames: $('#cef-hostnames').value.trim(),
              comment: $('#cef-comment').value.trim(),
            }),
          });
          showToast('已添加到 Hosts 同步列表（已开启网卡 IP 自动跟随）', 'success');
          closeModal();
          loadEntries();
        } catch (err) {
          showToast(err.message, 'error');
        }
      });
    },
    async deleteClient(id) {
      if (!confirm('确定移除该客户端记录？（已绑定的 Hosts 条目不会被删除）')) return;
      try {
        await api(`/api/clients/${id}`, { method: 'DELETE' });
        showToast('客户端已移除', 'success');
        loadClients();
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
    copyToken(tok) {
      copyText(tok, '已复制 Token');
    },
    async deleteToken(id) {
      if (!confirm('确定删除该 Token？（删除后使用该 Token 的客户端将无法继续认证）')) return;
      try {
        await api(`/api/tokens/${id}`, { method: 'DELETE' });
        showToast('Token 已删除', 'success');
        showTokensModal();
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
    editEntry(id) {
      const e = state.entries.find((x) => x.id === id);
      if (e) showEntryModal(e);
    },
    async deleteEntry(id) {
      if (!confirm('确定删除该条目？')) return;
      try {
        await api(`/api/entries/${id}`, { method: 'DELETE' });
        showToast('条目已删除', 'success');
        loadEntries();
      } catch (err) {
        showToast(err.message, 'error');
      }
    },
  };

  async function boot() {
    const initialTab = window.location.hash.replace(/^#/, '')
      || (() => { try { return localStorage.getItem('hc_active_tab'); } catch { return ''; } })()
      || 'hosts';
    try {
      const st = await api('/api/auth/status');
      if (!st.configured) {
        showAuthOverlay('setup');
        return;
      }
      if (!st.authenticated) {
        setAuthToken('');
        showAuthOverlay('login');
        return;
      }
      hideAuthOverlay();
      activateTab(initialTab);
      await loadAll();
    } catch (err) {
      showToast(err.message, 'error');
    }
  }

  boot();
})();
