(() => {
  'use strict';

  const PRESETS = [
    { label: 'OpenAI', name: 'OpenAI', api_type: 'openai_compatible', base_url: 'https://api.openai.com/v1' },
    { label: 'Anthropic', name: 'Anthropic', api_type: 'anthropic', base_url: 'https://api.anthropic.com' },
    { label: 'Gemini', name: 'Google Gemini', api_type: 'gemini', base_url: 'https://generativelanguage.googleapis.com/v1beta/openai' },
    { label: 'OpenRouter', name: 'OpenRouter', api_type: 'openai_compatible', base_url: 'https://openrouter.ai/api/v1' },
    { label: 'NVIDIA NIM', name: 'NVIDIA NIM', api_type: 'openai_compatible', base_url: 'https://integrate.api.nvidia.com/v1' },
    { label: 'Groq', name: 'Groq', api_type: 'openai_compatible', base_url: 'https://api.groq.com/openai/v1' },
    { label: 'DeepSeek', name: 'DeepSeek', api_type: 'openai_compatible', base_url: 'https://api.deepseek.com/v1' },
    { label: 'Ollama', name: 'Local Ollama', api_type: 'local', base_url: 'http://127.0.0.1:11434' },
    { label: 'LM Studio', name: 'LM Studio', api_type: 'local', base_url: 'http://127.0.0.1:1234/v1' },
  ];

  const ROUTING_SLOTS = [
    { key: 'default_model', label: 'Default Model', hint: 'Primary gateway route (`cosplay-default`). Used when no specific model is requested.', required: true },
    { key: 'primary_coding_model', label: 'Coding Slot', hint: 'Route for `cosplay-coding` (falls back to Default if empty).', optional: true },
    { key: 'fast_tasks_model', label: 'Fast Slot', hint: 'Lightweight tasks (`cosplay-fast`).', optional: true },
    { key: 'heavy_analysis_model', label: 'Reasoning Slot', hint: 'Deep analysis (`cosplay-reasoning`).', optional: true },
    { key: 'research_model', label: 'Research Slot', hint: 'Long-context research (`cosplay-research`).', optional: true },
    { key: 'fallback_1', label: 'Fallback 1', hint: 'First automatic failover provider:model if primary fails or rate-limits.', optional: true },
    { key: 'fallback_2', label: 'Fallback 2', hint: 'Second automatic failover target.', optional: true },
    { key: 'fallback_3', label: 'Fallback 3', hint: 'Third automatic failover target.', optional: true },
  ];

  const THINKING_SLOTS = [
    { key: 'default_thinking', routeKey: 'default_model', label: 'Default Slot' },
    { key: 'primary_coding_thinking', routeKey: 'primary_coding_model', label: 'Coding Slot' },
    { key: 'fast_tasks_thinking', routeKey: 'fast_tasks_model', label: 'Fast Slot' },
    { key: 'heavy_analysis_thinking', routeKey: 'heavy_analysis_model', label: 'Reasoning Slot' },
    { key: 'research_thinking', routeKey: 'research_model', label: 'Research Slot' },
    { key: 'fallback_1_thinking', routeKey: 'fallback_1', label: 'Fallback 1' },
    { key: 'fallback_2_thinking', routeKey: 'fallback_2', label: 'Fallback 2' },
    { key: 'fallback_3_thinking', routeKey: 'fallback_3', label: 'Fallback 3' },
  ];

  const THINKING_LEVELS = [
    { value: 'auto', label: 'Auto (client / provider default)' },
    { value: 'off', label: 'Off (disabled)' },
    { value: 'light', label: 'Light (low effort)' },
    { value: 'balanced', label: 'Balanced (medium effort)' },
    { value: 'deep', label: 'Deep (high effort)' },
    { value: 'xhigh', label: 'Extra High' },
    { value: 'max', label: 'Max' },
  ];

  const state = {
    activeView: 'view-connect',
    providers: [],
    modelsByProvider: {},
    routing: {},
    thinking: {},
    runtime: null,
    revealedToken: null,
    activeModalProviderId: null,
    checkPollTimer: null,
    modelsChecking: false,
  };

  async function api(method, path, body) {
    const opts = {
      method,
      headers: {
        'X-Cosplay-Admin': '1',
      },
    };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const resp = await fetch(path, opts);
    let data = null;
    try {
      data = await resp.json();
    } catch {
      data = null;
    }
    if (!resp.ok) {
      const msg = (data && (data.detail || data.message || (data.error && data.error.message))) || `HTTP ${resp.status}`;
      throw new Error(msg);
    }
    return data;
  }

  function $(id) {
    return document.getElementById(id);
  }

  function showToast(msg, kind = 'info') {
    const stack = $('toastStack');
    const el = document.createElement('div');
    el.className = `toast toast-${kind}`;
    el.textContent = msg;
    stack.appendChild(el);
    setTimeout(() => {
      el.remove();
    }, 3400);
  }

  function makeBadge(text, cls = 'badge-muted') {
    const span = document.createElement('span');
    span.className = `badge ${cls}`;
    span.textContent = text;
    return span;
  }

  function splitRef(ref) {
    if (!ref) return ['', ''];
    const idx = ref.indexOf(':');
    if (idx < 0) return [ref, ''];
    return [ref.slice(0, idx), ref.slice(idx + 1)];
  }

  function baseGatewayUrl() {
    // Use the address the browser actually loaded. runtime.server_port is the
    // saved setting and can differ until Cosplay is restarted, or when --port
    // overrides it.
    if (window.location.host) {
      return `${window.location.protocol}//${window.location.host}`;
    }
    const port = (state.runtime && state.runtime.server_port) || '8082';
    return `http://127.0.0.1:${port}`;
  }

  // --- Theme ---------------------------------------------------------------

  function initTheme() {
    const saved = localStorage.getItem('cosplay_theme') || 'dark';
    document.documentElement.setAttribute('data-theme', saved);
    $('btnThemeToggle').addEventListener('click', () => {
      const cur = document.documentElement.getAttribute('data-theme') || 'dark';
      const next = cur === 'dark' ? 'light' : 'dark';
      document.documentElement.setAttribute('data-theme', next);
      localStorage.setItem('cosplay_theme', next);
    });
  }

  // --- Navigation ----------------------------------------------------------

  function switchView(viewId) {
    state.activeView = viewId;
    document.querySelectorAll('.nav-tab').forEach((btn) => {
      btn.classList.toggle('active', btn.dataset.view === viewId);
    });
    document.querySelectorAll('.view').forEach((sec) => {
      sec.hidden = sec.id !== viewId;
    });

    const loaders = {
      'view-connect': () => {
        loadActivity();
        renderConnectSnippets();
      },
      'view-providers': () => loadProviders(),
      'view-routing': () => loadRoutingView(),
      'view-thinking': () => loadThinkingView(),
      'view-settings': () => loadSettingsView(),
    };
    const load = loaders[viewId];
    if (load) {
      Promise.resolve(load()).catch((err) => {
        showToast(err.message || 'Could not load this page.', 'error');
      });
    }
  }

  // --- Health & Runtime ----------------------------------------------------

  async function refreshHealth() {
    const dot = $('gatewayStatusDot');
    const txt = $('gatewayStatusText');
    try {
      const h = await api('GET', '/health');
      dot.className = 'status-dot ok';
      txt.textContent = `Online`;
      if (h.version) {
        $('gatewayVersionBadge').textContent = `v${h.version}`;
      }
    } catch {
      dot.className = 'status-dot err';
      txt.textContent = 'Offline';
    }
  }

  async function loadRuntime() {
    const rt = await api('GET', '/api/runtime');
    state.runtime = rt;
    const base = baseGatewayUrl();
    $('connOpenAIUrl').textContent = `${base}/v1`;
    $('connAnthropicUrl').textContent = base;
    $('connTokenDisplay').textContent = state.revealedToken || rt.api_auth_token_masked || 'Not configured';
    $('rtTokenMasked').textContent = rt.api_auth_token_masked || '—';
  }

  async function revealToken(copyToo = false) {
    try {
      const res = await api('POST', '/api/runtime/reveal-token', {});
      state.revealedToken = res.api_auth_token;
      $('connTokenDisplay').textContent = state.revealedToken;
      $('btnRevealToken').textContent = 'Hide';
      renderConnectSnippets();
      if (copyToo && state.revealedToken) {
        await navigator.clipboard.writeText(state.revealedToken);
        showToast('API token copied to clipboard', 'success');
      }
    } catch (err) {
      showToast(err.message, 'error');
    }
  }

  // --- Connect View --------------------------------------------------------

  function renderConnectSnippets() {
    const client = $('snippetClientSelect').value;
    const model = $('snippetModelSelect').value || 'cosplay-default';
    const base = baseGatewayUrl();
    const tok = state.revealedToken || '<YOUR_COSPLAY_TOKEN>';

    let text = '';
    switch (client) {
      case 'curl-openai':
        text = `curl ${base}/v1/chat/completions \\\n  -H "Authorization: Bearer ${tok}" \\\n  -H "Content-Type: application/json" \\\n  -d '{\n    "model": "${model}",\n    "messages": [{"role": "user", "content": "Hello from local gateway"}]\n  }'`;
        break;
      case 'curl-anthropic':
        text = `curl ${base}/v1/messages \\\n  -H "x-api-key: ${tok}" \\\n  -H "anthropic-version: 2023-06-01" \\\n  -H "Content-Type: application/json" \\\n  -d '{\n    "model": "${model}",\n    "max_tokens": 512,\n    "messages": [{"role": "user", "content": "Hello from Anthropic client"}]\n  }'`;
        break;
      case 'python-openai':
        text = `from openai import OpenAI\n\nclient = OpenAI(\n    base_url="${base}/v1",\n    api_key="${tok}",\n)\n\nresp = client.chat.completions.create(\n    model="${model}",\n    messages=[{"role": "user", "content": "Explain this repository."}],\n)\nprint(resp.choices[0].message.content)`;
        break;
      case 'claude-code':
        text = `# Linux / macOS\nexport ANTHROPIC_BASE_URL="${base}"\nexport ANTHROPIC_AUTH_TOKEN="${tok}"\nexport ANTHROPIC_MODEL="${model}"\nclaude\n\n# PowerShell (Windows)\n$env:ANTHROPIC_BASE_URL="${base}"\n$env:ANTHROPIC_AUTH_TOKEN="${tok}"\n$env:ANTHROPIC_MODEL="${model}"\nclaude`;
        break;
      case 'opencode-cline':
        text = `Provider Type : OpenAI Compatible\nBase URL      : ${base}/v1\nAPI Key       : ${tok}\nModel ID      : ${model}`;
        break;
      case 'aider':
        text = `export OPENAI_API_BASE="${base}/v1"\nexport OPENAI_API_KEY="${tok}"\naider --model openai/${model}`;
        break;
    }
    $('snippetCodeBlock').textContent = text;
  }

  function updateSnippetModelOptions() {
    const sel = $('snippetModelSelect');
    const cur = sel.value;
    const defaults = [
      'cosplay-default',
      'cosplay-coding',
      'cosplay-fast',
      'cosplay-reasoning',
      'cosplay-research',
    ];
    const discovered = [];
    for (const p of state.providers) {
      if (!p.enabled) continue;
      for (const m of (state.modelsByProvider[p.id] || [])) {
        if (!defaults.includes(m.model_id) && !discovered.includes(m.model_id)) {
          discovered.push(m.model_id);
        }
      }
    }
    sel.innerHTML = '';
    for (const id of [...defaults, ...discovered.slice(0, 40)]) {
      const opt = document.createElement('option');
      opt.value = id;
      opt.textContent = id;
      sel.appendChild(opt);
    }
    if ([...sel.options].some((o) => o.value === cur)) {
      sel.value = cur;
    }
    renderConnectSnippets();
  }

  async function loadActivity() {
    try {
      const data = await api('GET', '/api/activity');
      $('activityStats').textContent = `${data.total_requests} requests · ${data.error_requests} errors`;
      const tbody = $('activityTableBody');
      tbody.innerHTML = '';
      if (!data.entries || data.entries.length === 0) {
        const tr = document.createElement('tr');
        const td = document.createElement('td');
        td.colSpan = 6;
        td.className = 'empty-cell';
        td.textContent = 'No proxy requests recorded yet.';
        tr.appendChild(td);
        tbody.appendChild(tr);
        return;
      }
      for (const e of data.entries.slice(0, 25)) {
        const tr = document.createElement('tr');
        const tStr = e.timestamp ? new Date(e.timestamp).toLocaleTimeString() : '—';
        const targetStr = e.provider_name ? `${e.provider_name}: ${e.upstream_model}` : '—';
        const cells = [
          tStr,
          e.endpoint,
          e.requested_model,
          targetStr,
        ];
        for (const c of cells) {
          const td = document.createElement('td');
          td.textContent = c || '—';
          tr.appendChild(td);
        }
        const statusTd = document.createElement('td');
        const ok = e.status_code >= 200 && e.status_code < 400;
        statusTd.appendChild(makeBadge(String(e.status_code), ok ? 'badge-success' : 'badge-danger'));
        tr.appendChild(statusTd);

        const latTd = document.createElement('td');
        latTd.textContent = `${e.latency_ms} ms`;
        tr.appendChild(latTd);

        tbody.appendChild(tr);
      }
    } catch {
      // Ignore transient poll errors
    }
  }

  // --- Providers View ------------------------------------------------------

  async function loadProviders() {
    state.providers = await api('GET', '/api/providers');
    renderProviders();
    await Promise.all(
      state.providers.map(async (p) => {
        try {
          const res = await api('GET', `/api/providers/${encodeURIComponent(p.id)}/models`);
          state.modelsByProvider[p.id] = res.models || [];
        } catch {
          state.modelsByProvider[p.id] = [];
        }
      })
    );
    updateSnippetModelOptions();
  }

  function renderProviders() {
    const empty = $('providersEmpty');
    const grid = $('providersGrid');
    grid.innerHTML = '';
    if (!state.providers || state.providers.length === 0) {
      empty.hidden = false;
      return;
    }
    empty.hidden = true;

    for (const p of state.providers) {
      const card = document.createElement('article');
      card.className = `provider-card${p.enabled ? '' : ' disabled'}`;

      const top = document.createElement('div');
      top.className = 'provider-top';

      const info = document.createElement('div');
      const title = document.createElement('div');
      title.className = 'provider-title';
      title.textContent = p.name;
      const url = document.createElement('div');
      url.className = 'provider-url';
      url.textContent = p.base_url || '(default endpoint)';
      info.append(title, url);

      const statusBadge =
        p.connection_status === 'connected'
          ? makeBadge('Connected', 'badge-success')
          : p.connection_status === 'error'
          ? makeBadge('Error', 'badge-danger')
          : makeBadge('Unchecked', 'badge-muted');

      top.append(info, statusBadge);

      const stats = document.createElement('div');
      stats.className = 'provider-stats';
      stats.append(makeBadge(p.api_type));
      if (!p.enabled) stats.append(makeBadge('Disabled', 'badge-warning'));
      stats.append(makeBadge(`${p.model_count} models`));
      if (p.working_model_count > 0) stats.append(makeBadge(`${p.working_model_count} working`, 'badge-success'));
      if (p.failed_model_count > 0) stats.append(makeBadge(`${p.failed_model_count} failed`, 'badge-danger'));
      if (p.unchecked_model_count > 0 && p.working_model_count === 0 && p.failed_model_count === 0) {
        stats.append(makeBadge('Unverified', 'badge-muted'));
      }

      const actions = document.createElement('div');
      actions.className = 'provider-actions';

      const btnModels = document.createElement('button');
      btnModels.type = 'button';
      btnModels.className = 'btn btn-secondary btn-xs';
      btnModels.textContent = 'Models';
      btnModels.addEventListener('click', () => openModelsModal(p.id));

      const btnRefresh = document.createElement('button');
      btnRefresh.type = 'button';
      btnRefresh.className = 'btn btn-secondary btn-xs';
      btnRefresh.textContent = 'Refresh';
      btnRefresh.addEventListener('click', async () => {
        btnRefresh.disabled = true;
        try {
          const res = await api('POST', `/api/providers/${encodeURIComponent(p.id)}/refresh-models`, {});
          if (res.success) {
            showToast(`Discovered ${res.model_count} models`, 'success');
          } else {
            showToast(res.message || 'Discovery failed', 'error');
          }
          await loadProviders();
        } catch (err) {
          showToast(err.message, 'error');
        } finally {
          btnRefresh.disabled = false;
        }
      });

      const btnEdit = document.createElement('button');
      btnEdit.type = 'button';
      btnEdit.className = 'btn btn-ghost btn-xs';
      btnEdit.textContent = 'Edit';
      btnEdit.addEventListener('click', () => openEditProviderModal(p));

      const btnDel = document.createElement('button');
      btnDel.type = 'button';
      btnDel.className = 'btn btn-danger btn-xs';
      btnDel.textContent = 'Delete';
      btnDel.addEventListener('click', async () => {
        btnDel.disabled = true;
        try {
          await api('DELETE', `/api/providers/${encodeURIComponent(p.id)}`);
          showToast(`Deleted ${p.name}`, 'success');
          await loadProviders();
        } catch (err) {
          showToast(err.message, 'error');
          btnDel.disabled = false;
        }
      });

      actions.append(btnModels, btnRefresh, btnEdit, btnDel);
      card.append(top, stats, actions);
      grid.appendChild(card);
    }
  }

  function initProviderModal() {
    const chips = $('presetChips');
    for (const preset of PRESETS) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'btn btn-secondary btn-xs';
      btn.textContent = preset.label;
      btn.addEventListener('click', () => {
        $('provName').value = preset.name;
        $('provApiType').value = preset.api_type;
        $('provBaseUrl').value = preset.base_url;
      });
      chips.appendChild(btn);
    }

    $('btnValidateProvider').addEventListener('click', async () => {
      const notice = $('provValidateResult');
      notice.hidden = false;
      notice.className = 'notice mt-md';
      notice.textContent = 'Testing connection...';
      try {
        const headersObj = parseCustomHeaders($('provHeaders').value);
        const res = await api('POST', '/api/providers/validate', {
          api_type: $('provApiType').value,
          base_url: $('provBaseUrl').value.trim(),
          api_key: $('provApiKey').value.trim(),
          custom_headers: headersObj,
        });
        notice.className = `notice mt-md ${res.success ? 'ok' : 'err'}`;
        notice.textContent = res.details ? `${res.message} — ${res.details}` : res.message;
      } catch (err) {
        notice.className = 'notice mt-md err';
        notice.textContent = err.message;
      }
    });

    $('providerForm').addEventListener('submit', async (e) => {
      e.preventDefault();
      const editId = $('provEditId').value;
      const saveBtn = $('btnSaveProvider');
      saveBtn.disabled = true;

      try {
        const headersObj = parseCustomHeaders($('provHeaders').value);
        if (editId) {
          const patch = {
            name: $('provName').value.trim(),
            api_type: $('provApiType').value,
            base_url: $('provBaseUrl').value.trim(),
            custom_headers: headersObj,
            enabled: $('provEnabled').checked,
          };
          const keyVal = $('provApiKey').value.trim();
          if (keyVal !== '') {
            patch.api_key = keyVal;
          }
          await api('PUT', `/api/providers/${encodeURIComponent(editId)}`, patch);
          showToast('Provider updated', 'success');
        } else {
          const res = await api('POST', '/api/providers', {
            name: $('provName').value.trim(),
            api_type: $('provApiType').value,
            base_url: $('provBaseUrl').value.trim(),
            api_key: $('provApiKey').value.trim(),
            custom_headers: headersObj,
          });
          if (res.validation && res.validation.success) {
            showToast('Provider added & connected', 'success');
          } else {
            showToast('Provider saved (connection check failed)', 'warning');
          }
        }
        $('providerModal').hidden = true;
        await loadProviders();
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        saveBtn.disabled = false;
      }
    });
  }

  function parseCustomHeaders(raw) {
    const t = raw.trim();
    if (!t) return {};
    const parsed = JSON.parse(t);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('Custom headers must be a JSON object.');
    }
    return parsed;
  }

  function openAddProviderModal() {
    $('providerModalTitle').textContent = 'Add Provider';
    $('provEditId').value = '';
    $('provName').value = '';
    $('provApiType').value = 'openai_compatible';
    $('provBaseUrl').value = '';
    $('provApiKey').value = '';
    $('provKeyHint').textContent = '(stored locally in ~/.cosplay/providers.json)';
    $('provHeaders').value = '';
    $('provEnabledRow').hidden = true;
    $('provValidateResult').hidden = true;
    $('providerModal').hidden = false;
  }

  function openEditProviderModal(p) {
    $('providerModalTitle').textContent = `Edit ${p.name}`;
    $('provEditId').value = p.id;
    $('provName').value = p.name;
    $('provApiType').value = p.api_type;
    $('provBaseUrl').value = p.base_url;
    $('provApiKey').value = '';
    $('provKeyHint').textContent = p.has_api_key ? '(leave blank to keep existing key)' : '(no key set)';
    const existingHeaders = p.custom_headers && Object.keys(p.custom_headers).length ? p.custom_headers : null;
    $('provHeaders').value = existingHeaders ? JSON.stringify(existingHeaders, null, 2) : '';
    $('provEnabled').checked = !!p.enabled;
    $('provEnabledRow').hidden = false;
    $('provValidateResult').hidden = true;
    $('providerModal').hidden = false;
  }

  // --- Models Modal --------------------------------------------------------

  async function openModelsModal(providerId) {
    state.activeModalProviderId = providerId;
    const p = state.providers.find((x) => x.id === providerId);
    $('modelsModalTitle').textContent = p ? `${p.name} — Models` : 'Models';
    $('modelsSearchInput').value = '';
    $('modelsModal').hidden = false;
    await refreshModelsModal();
  }

  function stopModelsPoll() {
    clearTimeout(state.checkPollTimer);
    state.checkPollTimer = null;
    state.activeModalProviderId = null;
    state.modelsChecking = false;
  }

  async function refreshModelsModal() {
    const pid = state.activeModalProviderId;
    if (!pid || $('modelsModal').hidden) return;
    try {
      const res = await api('GET', `/api/providers/${encodeURIComponent(pid)}/models`);
      if (state.activeModalProviderId !== pid || $('modelsModal').hidden) return;
      state.modelsByProvider[pid] = res.models || [];
      state.modelsChecking = !!res.checking;
      renderModelsModalList(res.models || [], state.modelsChecking);

      clearTimeout(state.checkPollTimer);
      if (res.checking) {
        state.checkPollTimer = setTimeout(refreshModelsModal, 1500);
      } else {
        loadProviders().catch(() => {});
      }
    } catch (err) {
      if (state.activeModalProviderId !== pid) return;
      clearTimeout(state.checkPollTimer);
      state.modelsChecking = false;
      const btn = $('btnModalCheckAll');
      if (btn) {
        btn.disabled = false;
        btn.textContent = 'Check All Working';
      }
      showToast(err.message || 'Could not refresh models.', 'error');
    }
  }

  function renderModelsModalList(models, isChecking) {
    const filter = $('modelsSearchInput').value.trim().toLowerCase();
    const list = $('modelsListBody');
    list.innerHTML = '';

    const workingCount = models.filter((m) => m.status === 'working').length;
    const failedCount = models.filter((m) => m.status === 'failed').length;
    $('modelsModalSub').textContent = `${models.length} total · ${workingCount} working · ${failedCount} failed${isChecking ? ' · checking...' : ''}`;
    $('btnModalCheckAll').disabled = !!isChecking;
    $('btnModalCheckAll').textContent = isChecking ? 'Checking...' : 'Check All Working';

    const filtered = models.filter((m) => m.model_id.toLowerCase().includes(filter));
    if (filtered.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'empty-cell';
      empty.textContent = models.length === 0 ? 'No models discovered yet. Click Refresh List.' : 'No matching models.';
      list.appendChild(empty);
      return;
    }

    for (const m of filtered) {
      const row = document.createElement('div');
      row.className = 'model-row';

      const left = document.createElement('div');
      const idEl = document.createElement('div');
      idEl.className = 'model-id';
      idEl.textContent = m.model_id;
      left.appendChild(idEl);
      if (m.error_message) {
        const errEl = document.createElement('div');
        errEl.className = 'hint';
        errEl.textContent = m.error_message;
        left.appendChild(errEl);
      }

      const right = document.createElement('div');
      right.className = 'inline-controls';

      const statusBadge =
        m.status === 'working'
          ? makeBadge('Working', 'badge-success')
          : m.status === 'failed'
          ? makeBadge('Failed', 'badge-danger')
          : m.status === 'checking'
          ? makeBadge('Checking', 'badge-warning')
          : makeBadge('Unchecked', 'badge-muted');
      right.appendChild(statusBadge);

      const btnTest = document.createElement('button');
      btnTest.type = 'button';
      btnTest.className = 'btn btn-secondary btn-xs';
      btnTest.textContent = 'Test';
      btnTest.addEventListener('click', async () => {
        btnTest.disabled = true;
        btnTest.textContent = '...';
        try {
          const r = await api('POST', `/api/providers/${encodeURIComponent(state.activeModalProviderId)}/check-model`, {
            model_id: m.model_id,
          });
          showToast(r.success ? `${m.model_id}: Working` : `${m.model_id}: ${r.message}`, r.success ? 'success' : 'error');
          await refreshModelsModal();
        } catch (err) {
          showToast(err.message, 'error');
          btnTest.disabled = false;
          btnTest.textContent = 'Test';
        }
      });
      right.appendChild(btnTest);

      row.append(left, right);
      list.appendChild(row);
    }
  }

  // --- Routing View --------------------------------------------------------

  function allRoutingModelChoices() {
    const out = [];
    for (const p of state.providers) {
      if (!p.enabled) continue;
      for (const m of (state.modelsByProvider[p.id] || [])) {
        out.push({
          ref: `${p.id}:${m.model_id}`,
          label: `${p.name} / ${m.model_id}`,
          status: m.status,
        });
      }
    }
    return out;
  }

  async function loadRoutingView() {
    const [providers, routing] = await Promise.all([
      api('GET', '/api/providers'),
      api('GET', '/api/routing'),
    ]);
    state.providers = providers;
    state.routing = routing || {};
    await Promise.all(
      providers.map(async (p) => {
        const res = await api('GET', `/api/providers/${encodeURIComponent(p.id)}/models`);
        state.modelsByProvider[p.id] = res.models || [];
      })
    );
    renderRoutingView();
  }

  function renderRoutingView() {
    const container = $('routingSlotsList');
    container.innerHTML = '';
    const choices = allRoutingModelChoices();

    for (const slot of ROUTING_SLOTS) {
      const row = document.createElement('div');
      row.className = 'slot-row';

      const left = document.createElement('div');
      const title = document.createElement('div');
      title.className = 'slot-title';
      title.textContent = slot.label;
      if (slot.optional) title.appendChild(makeBadge('Optional'));
      const hint = document.createElement('div');
      hint.className = 'hint';
      hint.textContent = slot.hint;
      left.append(title, hint);

      const right = document.createElement('div');
      right.className = 'slot-control';

      const curVal = state.routing[slot.key] || '';
      const combo = createSearchableCombobox({
        value: curVal,
        placeholder: slot.optional ? 'None (fallback to Default)' : 'Select a provider:model...',
        allowClear: true,
        options: choices,
        onSelect: async (val) => {
          state.routing[slot.key] = val || null;
          try {
            await api('PUT', '/api/routing', { [slot.key]: val || null });
            showToast(`Updated ${slot.label}`, 'success');
          } catch (err) {
            showToast(err.message, 'error');
          }
        },
      });
      right.appendChild(combo);

      row.append(left, right);
      container.appendChild(row);
    }
  }

  function createSearchableCombobox({ value, placeholder, allowClear, options, onSelect }) {
    const wrap = document.createElement('div');
    wrap.className = 'combo';

    const trigger = document.createElement('button');
    trigger.type = 'button';
    trigger.className = 'combo-trigger';

    const valSpan = document.createElement('span');
    valSpan.className = 'combo-value';

    const badgeSlot = document.createElement('span');

    function syncTriggerDisplay(val) {
      badgeSlot.innerHTML = '';
      if (!val) {
        valSpan.textContent = placeholder;
        return;
      }
      const match = options.find((o) => o.ref === val);
      valSpan.textContent = match ? match.label : val;
      if (match) {
        if (match.status === 'working') badgeSlot.appendChild(makeBadge('Working', 'badge-success'));
        else if (match.status === 'failed') badgeSlot.appendChild(makeBadge('Failed', 'badge-danger'));
      }
    }
    syncTriggerDisplay(value);
    trigger.append(valSpan, badgeSlot);

    const menu = document.createElement('div');
    menu.className = 'combo-menu';
    menu.hidden = true;

    const search = document.createElement('input');
    search.type = 'search';
    search.className = 'combo-search';
    search.placeholder = 'Search models...';

    const optBox = document.createElement('div');
    optBox.className = 'combo-options';

    function renderOpts() {
      const q = search.value.trim().toLowerCase();
      optBox.innerHTML = '';
      if (allowClear) {
        const clr = document.createElement('button');
        clr.type = 'button';
        clr.className = `combo-option${!value ? ' selected' : ''}`;
        clr.textContent = placeholder;
        clr.addEventListener('click', () => {
          value = '';
          syncTriggerDisplay('');
          menu.hidden = true;
          onSelect('');
        });
        optBox.appendChild(clr);
      }

      const filtered = options.filter((o) => o.label.toLowerCase().includes(q) || o.ref.toLowerCase().includes(q));
      if (filtered.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'empty-cell';
        empty.textContent = 'No models available';
        optBox.appendChild(empty);
        return;
      }

      for (const o of filtered) {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = `combo-option${value === o.ref ? ' selected' : ''}`;

        const lbl = document.createElement('span');
        lbl.textContent = o.label;
        btn.appendChild(lbl);

        if (o.status === 'working') btn.appendChild(makeBadge('Working', 'badge-success'));
        else if (o.status === 'failed') btn.appendChild(makeBadge('Failed', 'badge-danger'));

        btn.addEventListener('click', () => {
          value = o.ref;
          syncTriggerDisplay(o.ref);
          menu.hidden = true;
          onSelect(o.ref);
        });
        optBox.appendChild(btn);
      }
    }

    trigger.addEventListener('click', (e) => {
      e.stopPropagation();
      const willOpen = menu.hidden;
      document.querySelectorAll('.combo-menu').forEach((m) => { m.hidden = true; });
      if (willOpen) {
        search.value = '';
        renderOpts();
        menu.hidden = false;
        search.focus();
      }
    });

    search.addEventListener('input', renderOpts);
    menu.addEventListener('click', (e) => e.stopPropagation());
    menu.append(search, optBox);
    wrap.append(trigger, menu);
    return wrap;
  }

  // --- Thinking View -------------------------------------------------------

  async function loadThinkingView() {
    const [providers, routing, thinking] = await Promise.all([
      api('GET', '/api/providers'),
      api('GET', '/api/routing'),
      api('GET', '/api/thinking'),
    ]);
    state.providers = providers;
    state.routing = routing || {};
    state.thinking = thinking || {};
    await Promise.all(
      providers.map(async (p) => {
        const res = await api('GET', `/api/providers/${encodeURIComponent(p.id)}/models`);
        state.modelsByProvider[p.id] = res.models || [];
      })
    );
    await renderThinkingView();
  }

  async function renderThinkingView() {
    const list = $('thinkingSlotsList');
    list.innerHTML = '';

    for (const slot of THINKING_SLOTS) {
      const assignedRef = state.routing[slot.routeKey] || state.routing.default_model || '';
      const [pid, mid] = splitRef(assignedRef);

      let caps = null;
      let modelStatus = 'unchecked';
      if (pid && mid) {
        const models = state.modelsByProvider[pid] || [];
        const rec = models.find((m) => m.model_id === mid);
        if (rec) modelStatus = rec.status;
        try {
          caps = await api(
            'GET',
            `/api/thinking/capabilities?provider_id=${encodeURIComponent(pid)}&model_id=${encodeURIComponent(mid)}`
          );
        } catch {
          caps = null;
        }
      }

      const row = document.createElement('div');
      row.className = 'slot-row';

      const left = document.createElement('div');
      const title = document.createElement('div');
      title.className = 'slot-title';
      title.textContent = slot.label;
      if (mid) {
        const prov = state.providers.find((p) => p.id === pid);
        const targetLabel = prov ? `${prov.name}: ${mid}` : mid;
        title.appendChild(makeBadge(targetLabel));
      } else {
        title.appendChild(makeBadge('Unassigned'));
      }

      const statusHint = document.createElement('div');
      statusHint.className = 'hint';
      const verifiedWorking = modelStatus === 'working' || (caps && caps.saved && caps.saved.verified);
      if (!mid) {
        statusHint.textContent = 'Assign a model in Routing to target a specific provider.';
      } else if (modelStatus === 'failed') {
        statusHint.textContent = 'Assigned model failed its last working check.';
      } else if (verifiedWorking && caps) {
        statusHint.textContent = caps.supports_thinking
          ? `Verified capability cap: rank ${caps.max_rank}/5.`
          : 'Verified: thinking disabled for this model.';
      } else {
        statusHint.textContent = 'Unverified model — run a working check in Providers to verify level caps.';
      }
      left.append(title, statusHint);

      const right = document.createElement('div');
      right.className = 'slot-control';

      const select = document.createElement('select');
      const currentVal = state.thinking[slot.key] || 'auto';
      const levelSupport = {};
      if (caps && Array.isArray(caps.levels)) {
        for (const lv of caps.levels) {
          levelSupport[lv.level] = lv.supported;
        }
      }

      for (const lv of THINKING_LEVELS) {
        const opt = document.createElement('option');
        opt.value = lv.value;
        let label = lv.label;
        if (verifiedWorking && lv.value !== 'auto' && lv.value !== 'off') {
          if (levelSupport[lv.value] === false) {
            label += ' (above model cap)';
          }
        }
        opt.textContent = label;
        select.appendChild(opt);
      }
      select.value = currentVal;
      select.addEventListener('change', async () => {
        state.thinking[slot.key] = select.value;
        try {
          await api('PUT', '/api/thinking', { [slot.key]: select.value });
          showToast(`Updated ${slot.label} thinking`, 'success');
        } catch (err) {
          showToast(err.message, 'error');
        }
      });

      right.appendChild(select);
      row.append(left, right);
      list.appendChild(row);
    }
  }

  // --- Settings & Diagnostics View ----------------------------------------

  async function loadSettingsView() {
    await loadRuntime();
    if (!state.runtime) return;
    $('rtPort').value = state.runtime.server_port;
    $('rtConnTimeout').value = state.runtime.connection_timeout;
    $('rtReadTimeout').value = state.runtime.http_read_timeout;
    $('rtRateReqs').value = state.runtime.rate_limit_requests;
    $('rtRateSecs').value = state.runtime.rate_limit_seconds;
    $('rtPortHint').hidden = true;
    await refreshDiagnostics(false);
  }

  async function refreshDiagnostics(showPanel = true) {
    try {
      const d = await api('GET', '/api/diagnostics');
      $('diagConfigDir').textContent = d.config_dir || '—';
      if (d.system) {
        $('diagRuntimeMem').textContent = `${d.system.os}/${d.system.arch} · ${d.system.alloc_mb.toFixed(1)} MB alloc · ${d.system.goroutines} goroutines`;
      }
      if (showPanel) {
        const pre = $('diagnosticsOutput');
        pre.textContent = JSON.stringify(d, null, 2);
        pre.hidden = false;
      }
    } catch (err) {
      if (showPanel) showToast(err.message, 'error');
    }
  }

  // --- Event Wiring --------------------------------------------------------

  function wireEvents() {
    document.addEventListener('click', () => {
      document.querySelectorAll('.combo-menu').forEach((m) => { m.hidden = true; });
    });

    document.querySelectorAll('#mainNav .nav-tab').forEach((btn) => {
      btn.addEventListener('click', () => switchView(btn.dataset.view));
    });

    document.querySelectorAll('[data-close-modal]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const id = btn.dataset.closeModal;
        $(id).hidden = true;
        if (id === 'modelsModal') stopModelsPoll();
      });
    });

    document.querySelectorAll('[data-copy-target]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const text = $(btn.dataset.copyTarget).textContent;
        await navigator.clipboard.writeText(text);
        showToast('Copied to clipboard', 'success');
      });
    });

    $('btnRevealToken').addEventListener('click', () => {
      if (state.revealedToken) {
        state.revealedToken = null;
        $('connTokenDisplay').textContent = (state.runtime && state.runtime.api_auth_token_masked) || '••••••••';
        $('btnRevealToken').textContent = 'Reveal';
        renderConnectSnippets();
      } else {
        revealToken(false);
      }
    });

    $('btnCopyToken').addEventListener('click', async () => {
      if (state.revealedToken) {
        await navigator.clipboard.writeText(state.revealedToken);
        showToast('API token copied to clipboard', 'success');
      } else {
        await revealToken(true);
      }
    });

    $('snippetClientSelect').addEventListener('change', renderConnectSnippets);
    $('snippetModelSelect').addEventListener('change', renderConnectSnippets);
    $('btnCopySnippet').addEventListener('click', async () => {
      await navigator.clipboard.writeText($('snippetCodeBlock').textContent);
      showToast('Snippet copied', 'success');
    });

    $('btnRefreshActivity').addEventListener('click', loadActivity);
    $('btnQuickAddProvider').addEventListener('click', () => {
      switchView('view-providers');
      openAddProviderModal();
    });
    $('btnAddProvider').addEventListener('click', openAddProviderModal);
    $('btnEmptyAddProvider').addEventListener('click', openAddProviderModal);

    $('modelsSearchInput').addEventListener('input', () => {
      const pid = state.activeModalProviderId;
      if (pid) renderModelsModalList(state.modelsByProvider[pid] || [], state.modelsChecking);
    });

    $('btnModalRefreshModels').addEventListener('click', async () => {
      const pid = state.activeModalProviderId;
      if (!pid) return;
      $('btnModalRefreshModels').disabled = true;
      try {
        const res = await api('POST', `/api/providers/${encodeURIComponent(pid)}/refresh-models`, {});
        showToast(res.success ? `Refreshed ${res.model_count} models` : res.message, res.success ? 'success' : 'error');
        await refreshModelsModal();
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        $('btnModalRefreshModels').disabled = false;
      }
    });

    $('btnModalCheckAll').addEventListener('click', async () => {
      const pid = state.activeModalProviderId;
      if (!pid) return;
      try {
        await api('POST', `/api/providers/${encodeURIComponent(pid)}/check-working`, {});
        showToast('Background model checks started', 'info');
        await refreshModelsModal();
      } catch (err) {
        showToast(err.message, 'error');
      }
    });

    $('btnSaveRouting').addEventListener('click', async () => {
      try {
        await api('PUT', '/api/routing', state.routing);
        showToast('All routing saved', 'success');
      } catch (err) {
        showToast(err.message, 'error');
      }
    });

    $('btnSaveThinking').addEventListener('click', async () => {
      try {
        await api('PUT', '/api/thinking', state.thinking);
        showToast('All thinking settings saved', 'success');
      } catch (err) {
        showToast(err.message, 'error');
      }
    });

    $('runtimeForm').addEventListener('submit', async (e) => {
      e.preventDefault();
      try {
        const res = await api('PUT', '/api/runtime', {
          server_port: parseInt($('rtPort').value, 10),
          connection_timeout: parseInt($('rtConnTimeout').value, 10),
          http_read_timeout: parseInt($('rtReadTimeout').value, 10),
          rate_limit_requests: parseInt($('rtRateReqs').value, 10),
          rate_limit_seconds: parseInt($('rtRateSecs').value, 10),
        });
        state.runtime = res.runtime;
        $('rtPortHint').hidden = !res.restart_required;
        showToast('Runtime settings saved', 'success');
      } catch (err) {
        showToast(err.message, 'error');
      }
    });

    $('btnRegenerateToken').addEventListener('click', async () => {
      try {
        const res = await api('POST', '/api/runtime/regenerate-token', {});
        state.revealedToken = res.api_auth_token;
        $('rtTokenMasked').textContent = res.api_auth_token_masked;
        $('connTokenDisplay').textContent = res.api_auth_token;
        $('btnRevealToken').textContent = 'Hide';
        renderConnectSnippets();
        showToast('Gateway auth token rotated', 'success');
      } catch (err) {
        showToast(err.message, 'error');
      }
    });

    $('btnRunDiagnostics').addEventListener('click', () => refreshDiagnostics(true));
    $('btnOpenResetModal').addEventListener('click', () => {
      $('resetModal').hidden = false;
    });

    $('btnConfirmReset').addEventListener('click', async () => {
      try {
        await api('POST', '/api/reset-data', { confirm: true });
        state.revealedToken = null;
        $('resetModal').hidden = true;
        showToast('Configuration reset to clean defaults', 'success');
        await Promise.all([loadRuntime(), loadProviders(), loadActivity()]);
      } catch (err) {
        showToast(err.message, 'error');
      }
    });
  }

  async function init() {
    initTheme();
    initProviderModal();
    wireEvents();
    await refreshHealth();
    try {
      await loadRuntime();
      await loadProviders();
      await loadActivity();
    } catch (err) {
      showToast(err.message, 'error');
    }
    renderConnectSnippets();
  }

  document.addEventListener('DOMContentLoaded', init);
})();
