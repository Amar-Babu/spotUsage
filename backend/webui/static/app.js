// Vanilla JS, no build step — matches this file's queue-item requirement.
// Everything here talks to the same REST API the Electron app and CLI use.

const API = ''; // same-origin: webui is served by the same backend it calls

async function apiGet(path) {
    const res = await fetch(API + path);
    if (!res.ok) throw new Error(`${path}: ${res.status}`);
    return res.json();
}

async function apiPost(path, body) {
    const res = await fetch(API + path, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body || {}),
    });
    if (!res.ok) throw new Error(`${path}: ${res.status}`);
    return res.json().catch(() => ({}));
}

// ---------- Tab navigation ----------
document.querySelectorAll('.nav-item').forEach((btn) => {
    btn.addEventListener('click', () => {
        document.querySelectorAll('.nav-item').forEach((b) => b.classList.remove('active'));
        document.querySelectorAll('.tab-panel').forEach((p) => (p.style.display = 'none'));
        btn.classList.add('active');
        const tab = btn.dataset.tab;
        document.getElementById('tab-' + tab).style.display = '';
        const titles = {
            overview: ['Overview', 'Live usage across your session and weekly windows'],
            connect: ['Connect', 'Point any Claude agent or tool at the SpotUsage gateway'],
            controls: ['Thresholds', 'Configure when the gateway pauses requests'],
            settings: ['Settings', 'Model mappings and general configuration'],
        };
        document.getElementById('pageTitle').textContent = titles[tab][0];
        document.getElementById('pageDesc').textContent = titles[tab][1];
    });
});

// ---------- Copy buttons ----------
document.addEventListener('click', (e) => {
    if (!e.target.classList.contains('copy-btn')) return;
    const targetId = e.target.dataset.copyTarget;
    const el = document.getElementById(targetId);
    const text = el.textContent.replace(/Copy$/, '').trim();
    navigator.clipboard.writeText(text).then(() => {
        e.target.textContent = 'Copied';
        e.target.classList.add('copied');
        setTimeout(() => {
            e.target.textContent = 'Copy';
            e.target.classList.remove('copied');
        }, 1500);
    });
});

// setCodeBlock fills a .code-block container with a text node (safe against
// the container's content containing HTML-meaningful characters, e.g. a
// gateway URL) plus its copy button, built via DOM APIs rather than
// innerHTML+template-string interpolation.
function setCodeBlock(elementId, code) {
    const el = document.getElementById(elementId);
    el.replaceChildren();
    el.appendChild(document.createTextNode(code));
    const btn = document.createElement('button');
    btn.className = 'copy-btn';
    btn.dataset.copyTarget = elementId;
    btn.textContent = 'Copy';
    el.appendChild(btn);
}

// ---------- Formatting helpers ----------
function fmtPercent(p) {
    return p < 0 ? '—' : `${p.toFixed(1)}%`;
}

function fmtResetTime(iso) {
    if (!iso) return null;
    return new Date(iso).toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' });
}

function statusColor(percent, threshold) {
    if (percent < 0) return 'var(--text-tertiary)';
    if (percent >= threshold) return 'var(--danger)';
    if (percent >= threshold * 0.8) return 'var(--warning)';
    return 'var(--success)';
}

function dotClass(percent, threshold) {
    if (percent < 0) return 'gray';
    if (percent >= threshold) return 'red';
    if (percent >= threshold * 0.8) return 'orange';
    return 'green';
}

// ---------- Overview + sidebar refresh ----------
let lastConfig = null;

async function refreshStatus() {
    let status;
    try {
        status = await apiGet('/api/status');
    } catch (err) {
        document.getElementById('sourceBadge').textContent = 'offline';
        document.getElementById('sourceBadge').className = 'badge badge-danger';
        return;
    }

    document.getElementById('sourceBadge').textContent = status.usage_source === 'live' ? 'Live data' : 'Estimated';
    document.getElementById('sourceBadge').className = 'badge ' + (status.usage_source === 'live' ? 'badge-success' : 'badge-warning');

    // Overview cards
    const sPct = status.session_usage_percent ?? -1;
    const wPct = status.weekly_usage_percent ?? -1;
    const sThresh = status.session_threshold_percentage ?? 80;
    const wThresh = status.weekly_threshold_percentage ?? 80;

    document.getElementById('sessionPercent').textContent = fmtPercent(sPct);
    document.getElementById('sessionPercent').style.color = statusColor(sPct, sThresh);
    document.getElementById('sessionBarFill').style.width = Math.max(0, Math.min(sPct, 100)) + '%';
    document.getElementById('sessionBarFill').style.background = statusColor(sPct, sThresh);
    document.getElementById('sessionTokens').textContent = (status.session_tokens_used ?? 0).toLocaleString() + ' tokens';
    document.getElementById('sessionReset').textContent = fmtResetTime(status.session_next_expiry) ? 'Resets ' + fmtResetTime(status.session_next_expiry) : `Threshold ${sThresh}%`;

    document.getElementById('weeklyPercent').textContent = fmtPercent(wPct);
    document.getElementById('weeklyPercent').style.color = statusColor(wPct, wThresh);
    document.getElementById('weeklyBarFill').style.width = Math.max(0, Math.min(wPct, 100)) + '%';
    document.getElementById('weeklyBarFill').style.background = statusColor(wPct, wThresh);
    document.getElementById('weeklyTokens').textContent = (status.weekly_tokens_used ?? 0).toLocaleString() + ' tokens';
    document.getElementById('weeklyReset').textContent = fmtResetTime(status.weekly_next_expiry) ? 'Resets ' + fmtResetTime(status.weekly_next_expiry) : `Threshold ${wThresh}%`;

    // System card
    document.getElementById('statDataSource').textContent = status.usage_source === 'live' ? 'Live (Anthropic reported)' : 'Estimated (local)';
    document.getElementById('statDataSource').className = 'badge ' + (status.usage_source === 'live' ? 'badge-success' : 'badge-warning');
    document.getElementById('statGateway').textContent = status.is_blocked ? 'Blocked' : 'Open';
    document.getElementById('statGateway').className = 'badge ' + (status.is_blocked ? 'badge-danger' : 'badge-success');
    document.getElementById('statSessionThreshold').textContent = sThresh + '%';
    document.getElementById('statWeeklyThreshold').textContent = wThresh + '%';
    document.getElementById('statLastScan').textContent = status.last_scan ? new Date(status.last_scan).toLocaleTimeString() : '—';

    // Sidebar pills
    document.getElementById('sessionDot').className = 'dot ' + dotClass(sPct, sThresh);
    document.getElementById('sessionPill').textContent = 'Session ' + (sPct < 0 ? '—' : Math.round(sPct) + '%');
    document.getElementById('gatewayDot').className = 'dot ' + (status.is_blocked ? 'red' : 'green');
    document.getElementById('gatewayPill').textContent = 'Gateway ' + (status.is_blocked ? 'blocked' : 'active');

    // Thresholds tab controls
    document.getElementById('ctrlRunning').textContent = status.is_running ? 'Running' : 'Stopped';
    document.getElementById('ctrlRunning').className = 'badge ' + (status.is_running ? 'badge-success' : 'badge-danger');
    document.getElementById('ctrlBlocked').textContent = status.is_blocked ? 'Blocked' : 'Open';
    document.getElementById('ctrlBlocked').className = 'badge ' + (status.is_blocked ? 'badge-danger' : 'badge-success');
    document.getElementById('btnStartGateway').disabled = status.is_running;
    document.getElementById('btnStopGateway').disabled = !status.is_running;

    // Connect tab reachability (gateway itself, not the API)
    if (lastConfig) {
        const gwUrl = `http://localhost:${lastConfig.gateway_port || 8080}`;
        fetch(gwUrl + '/health').then((r) => {
            document.getElementById('connectReachable').textContent = r.ok ? 'Reachable' : 'Unreachable';
            document.getElementById('connectReachable').className = 'badge ' + (r.ok ? 'badge-success' : 'badge-danger');
        }).catch(() => {
            document.getElementById('connectReachable').textContent = 'Unreachable';
            document.getElementById('connectReachable').className = 'badge badge-danger';
        });
    }
}

async function refreshConfig() {
    let config;
    try {
        config = await apiGet('/api/config');
    } catch (err) {
        return;
    }
    lastConfig = config;

    // Thresholds tab
    document.getElementById('sessionThresholdRange').value = config.session_threshold_percentage;
    document.getElementById('sessionThresholdInput').value = config.session_threshold_percentage;
    document.getElementById('weeklyThresholdRange').value = config.weekly_threshold_percentage;
    document.getElementById('weeklyThresholdInput').value = config.weekly_threshold_percentage;

    // Settings tab
    document.getElementById('cfgGatewayPort').textContent = config.gateway_port || 8080;
    document.getElementById('cfgApiPort').textContent = config.api_port || 8000;
    document.getElementById('cfgNotifFreq').textContent = (config.notification_freq || 5) + '% increments';
    document.getElementById('refreshIntervalInput').value = config.refresh_interval_seconds || 600;

    // Connect tab
    const gwUrl = `http://localhost:${config.gateway_port || 8080}`;
    document.getElementById('connectGatewayUrl').textContent = gwUrl + ' — every request an agent makes flows through here on its way to Claude.';
    setCodeBlock('envSnippet', `export ANTHROPIC_API_BASE_URL="${gwUrl}"`);

    renderModelMappings(config.model_mappings || {});
}

function renderModelMappings(mappings) {
    // Built with createElement/textContent rather than innerHTML+template
    // strings — exposed/claude are user-entered model names, and a naive
    // string-escape-then-interpolate approach here would only be safe for
    // text-node context, not for the data-remove-model="..." attribute this
    // used to build (a model name containing a `"` could break out of the
    // attribute). DOM construction has no injection surface to get wrong.
    const list = document.getElementById('modelsList');
    list.replaceChildren();

    const entries = Object.entries(mappings);
    if (entries.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'empty-state';
        empty.textContent = 'No models configured yet';
        list.appendChild(empty);
        return;
    }

    for (const [exposed, claude] of entries) {
        const item = document.createElement('div');
        item.className = 'model-item';

        const info = document.createElement('div');
        info.className = 'model-info';

        const label = document.createElement('span');
        label.className = 'label';
        label.textContent = exposed;

        const arrow = document.createElement('span');
        arrow.className = 'arrow';
        arrow.textContent = '→';

        const value = document.createElement('span');
        value.className = 'value';
        value.textContent = claude;

        info.append(label, arrow, value);

        const removeBtn = document.createElement('button');
        removeBtn.className = 'btn btn-sm btn-danger';
        removeBtn.textContent = 'Remove';
        removeBtn.addEventListener('click', () => removeModelMapping(exposed));

        item.append(info, removeBtn);
        list.appendChild(item);
    }
}

async function removeModelMapping(exposed) {
    const mappings = { ...(lastConfig.model_mappings || {}) };
    delete mappings[exposed];
    await apiPost('/api/config', { model_mappings: mappings });
    refreshConfig();
}

// ---------- Actions ----------
document.getElementById('btnStartGateway').addEventListener('click', async () => {
    await apiPost('/api/gateway/start');
    refreshStatus();
});

document.getElementById('btnStopGateway').addEventListener('click', async () => {
    await apiPost('/api/gateway/stop');
    refreshStatus();
});

document.getElementById('sessionThresholdRange').addEventListener('input', (e) => {
    document.getElementById('sessionThresholdInput').value = e.target.value;
});
document.getElementById('sessionThresholdInput').addEventListener('input', (e) => {
    document.getElementById('sessionThresholdRange').value = e.target.value;
});
document.getElementById('weeklyThresholdRange').addEventListener('input', (e) => {
    document.getElementById('weeklyThresholdInput').value = e.target.value;
});
document.getElementById('weeklyThresholdInput').addEventListener('input', (e) => {
    document.getElementById('weeklyThresholdRange').value = e.target.value;
});

document.getElementById('btnSaveThresholds').addEventListener('click', async () => {
    const msg = document.getElementById('thresholdMessage');
    try {
        await apiPost('/api/config', {
            session_threshold_percentage: parseFloat(document.getElementById('sessionThresholdInput').value),
            weekly_threshold_percentage: parseFloat(document.getElementById('weeklyThresholdInput').value),
        });
        msg.className = 'message success';
        msg.textContent = 'Thresholds saved';
        refreshConfig();
    } catch (err) {
        msg.className = 'message error';
        msg.textContent = 'Failed to save: ' + err.message;
    }
});

document.getElementById('btnAddModel').addEventListener('click', async () => {
    const exposed = document.getElementById('exposedModelInput').value.trim();
    const claude = document.getElementById('claudeModelInput').value.trim();
    if (!exposed || !claude) return;
    const mappings = { ...(lastConfig.model_mappings || {}), [exposed]: claude };
    await apiPost('/api/config', { model_mappings: mappings });
    document.getElementById('exposedModelInput').value = '';
    document.getElementById('claudeModelInput').value = '';
    refreshConfig();
});


document.getElementById('btnSaveRefresh').addEventListener('click', async () => {
    const msg = document.getElementById('settingsMessage');
    const seconds = parseInt(document.getElementById('refreshIntervalInput').value, 10);
    if (isNaN(seconds) || seconds <= 0) {
        msg.className = 'message error';
        msg.textContent = 'Refresh interval must be a positive number';
        return;
    }
    try {
        await apiPost('/api/config', { refresh_interval_seconds: seconds });
        msg.className = 'message success';
        msg.textContent = 'Refresh interval updated';
    } catch (err) {
        msg.className = 'message error';
        msg.textContent = 'Failed to update: ' + err.message;
    }
});

// ---------- Boot ----------
refreshConfig();
refreshStatus();
setInterval(refreshStatus, 5000);
setInterval(refreshConfig, 15000);
