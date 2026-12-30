import React, { useState, useEffect } from 'react';
import '../styles/controls.css';

interface ControlsProps {
    status: any;
    onStatusChange: (status: any) => void;
}

const Controls: React.FC<ControlsProps> = ({ status, onStatusChange }) => {
    const [config, setConfig] = useState<any>(null);
    const [sessionThreshold, setSessionThreshold] = useState(80);
    const [weeklyThreshold, setWeeklyThreshold] = useState(80);
    const [sessionLimit, setSessionLimit] = useState('');
    const [weeklyLimit, setWeeklyLimit] = useState('');
    const [sessionThresholdEnabled, setSessionThresholdEnabled] = useState(true);
    const [weeklyThresholdEnabled, setWeeklyThresholdEnabled] = useState(true);
    const [loading, setLoading] = useState(false);
    const [message, setMessage] = useState('');
    const [refreshingUsage, setRefreshingUsage] = useState(false);

    useEffect(() => {
        const loadConfig = async () => {
            try {
                const result = await (window as any).api.getConfig();
                setConfig(result);
                setSessionThreshold(result.session_threshold_percentage ?? 80);
                setWeeklyThreshold(result.weekly_threshold_percentage ?? 80);
                setSessionLimit(
                    result.session_token_limit ? String(result.session_token_limit) : ''
                );
                setWeeklyLimit(result.weekly_token_limit ? String(result.weekly_token_limit) : '');
                setSessionThresholdEnabled(result.session_threshold_enabled ?? true);
                setWeeklyThresholdEnabled(result.weekly_threshold_enabled ?? true);
            } catch (err) {
                console.error('Failed to load config:', err);
            }
        };
        loadConfig();
    }, []);

    const refreshStatus = async () => {
        const newStatus = await (window as any).api.getStatus();
        onStatusChange(newStatus);
    };

    const handleStartGateway = async () => {
        setLoading(true);
        setMessage('');
        try {
            await (window as any).api.startGateway();
            setMessage('✅ Gateway started successfully');
            await refreshStatus();
        } catch (err: any) {
            setMessage('❌ Failed to start gateway: ' + err.message);
        } finally {
            setLoading(false);
        }
    };

    const handleStopGateway = async () => {
        setLoading(true);
        setMessage('');
        try {
            await (window as any).api.stopGateway();
            setMessage('✅ Gateway stopped successfully');
            await refreshStatus();
        } catch (err: any) {
            setMessage('❌ Failed to stop gateway: ' + err.message);
        } finally {
            setLoading(false);
        }
    };

    const handleSaveThresholds = async () => {
        setLoading(true);
        setMessage('');
        try {
            const body: any = {
                session_threshold_percentage: sessionThreshold,
                weekly_threshold_percentage: weeklyThreshold,
                session_threshold_enabled: sessionThresholdEnabled,
                weekly_threshold_enabled: weeklyThresholdEnabled,
            };
            if (sessionLimit) body.session_token_limit = parseInt(sessionLimit, 10);
            if (weeklyLimit) body.weekly_token_limit = parseInt(weeklyLimit, 10);

            await (window as any).api.updateConfig(body);
            setMessage('✅ Thresholds updated successfully');
            await refreshStatus();
        } catch (err: any) {
            setMessage('❌ Failed to update thresholds: ' + err.message);
        } finally {
            setLoading(false);
        }
    };

    const handleForceUsageRefresh = async () => {
        setRefreshingUsage(true);
        setMessage('');
        try {
            const newStatus = await (window as any).api.forceUsageRefresh();
            onStatusChange(newStatus);
            setMessage('✅ Usage refreshed from Anthropic');
        } catch (err: any) {
            setMessage('❌ ' + err.message);
        } finally {
            setRefreshingUsage(false);
        }
    };

    if (!config) {
        return <div className="empty-state">Loading…</div>;
    }

    return (
        <>
            <div className="page-section">
                <div className="card">
                    <h2>Gateway control</h2>
                    <div className="control-section" style={{ marginTop: 14 }}>
                        <div className="status-display">
                            <span
                                className={`badge ${status?.is_running ? 'badge-success' : 'badge-danger'}`}
                            >
                                {status?.is_running ? 'Running' : 'Stopped'}
                            </span>
                            <span
                                className={`badge ${status?.is_blocked ? 'badge-danger' : 'badge-success'}`}
                            >
                                {status?.is_blocked ? 'Blocked' : 'Open'}
                            </span>
                        </div>
                        <div className="button-group">
                            <button
                                className="btn btn-primary"
                                onClick={handleStartGateway}
                                disabled={loading || status?.is_running}
                            >
                                Start gateway
                            </button>
                            <button
                                className="btn btn-danger"
                                onClick={handleStopGateway}
                                disabled={loading || !status?.is_running}
                            >
                                Stop gateway
                            </button>
                        </div>
                    </div>
                </div>
            </div>

            <div className="page-section">
                <div className="card">
                    <div className="card-header-row">
                        <h2>Threshold configuration</h2>
                        <button
                            className="btn btn-secondary"
                            onClick={handleForceUsageRefresh}
                            disabled={refreshingUsage}
                            title="Bypass the normal 5-minute cache and check Anthropic right now"
                        >
                            <span className={refreshingUsage ? 'spin' : ''}>⟳</span> Refresh usage
                            now
                        </button>
                    </div>
                    <p className="card-desc">
                        Session and weekly usage are normally read live from Anthropic (the same
                        numbers Claude Code's own /usage shows), refreshed at most every 5 minutes.
                        Use "Refresh usage now" to force an immediate check — useful if Anthropic
                        resets your quota early and spotUsage hasn't caught up yet. Token limits
                        below are only used as a fallback estimate if the live fetch ever fails.
                    </p>

                    <div className="control-section">
                        <div className="threshold-label-row">
                            <label htmlFor="session-threshold">Session (5h) Threshold (%)</label>
                            <label
                                className="toggle-switch"
                                title="When off, session usage never blocks requests"
                            >
                                <input
                                    type="checkbox"
                                    checked={sessionThresholdEnabled}
                                    onChange={(e) => setSessionThresholdEnabled(e.target.checked)}
                                    disabled={loading}
                                />
                                <span className="toggle-slider" />
                                <span className="toggle-text">
                                    {sessionThresholdEnabled ? 'Enabled' : 'Disabled'}
                                </span>
                            </label>
                        </div>
                        <div
                            className="input-group"
                            style={{ opacity: sessionThresholdEnabled ? 1 : 0.4 }}
                        >
                            <input
                                id="session-threshold"
                                type="range"
                                min="10"
                                max="100"
                                step="5"
                                value={sessionThreshold}
                                onChange={(e) => setSessionThreshold(parseFloat(e.target.value))}
                                disabled={loading || !sessionThresholdEnabled}
                            />
                            <input
                                type="number"
                                min="10"
                                max="100"
                                value={sessionThreshold}
                                onChange={(e) => setSessionThreshold(parseFloat(e.target.value))}
                                disabled={loading || !sessionThresholdEnabled}
                            />
                            <span className="unit">%</span>
                        </div>
                        <label htmlFor="session-limit">Session token limit (fallback only)</label>
                        <input
                            id="session-limit"
                            type="number"
                            placeholder="e.g. 180000000 — leave blank if unknown"
                            value={sessionLimit}
                            onChange={(e) => setSessionLimit(e.target.value)}
                            disabled={loading}
                        />
                    </div>

                    <div className="control-section">
                        <div className="threshold-label-row">
                            <label htmlFor="weekly-threshold">Weekly (7d) Threshold (%)</label>
                            <label
                                className="toggle-switch"
                                title="When off, weekly usage never blocks requests"
                            >
                                <input
                                    type="checkbox"
                                    checked={weeklyThresholdEnabled}
                                    onChange={(e) => setWeeklyThresholdEnabled(e.target.checked)}
                                    disabled={loading}
                                />
                                <span className="toggle-slider" />
                                <span className="toggle-text">
                                    {weeklyThresholdEnabled ? 'Enabled' : 'Disabled'}
                                </span>
                            </label>
                        </div>
                        <div
                            className="input-group"
                            style={{ opacity: weeklyThresholdEnabled ? 1 : 0.4 }}
                        >
                            <input
                                id="weekly-threshold"
                                type="range"
                                min="10"
                                max="100"
                                step="5"
                                value={weeklyThreshold}
                                onChange={(e) => setWeeklyThreshold(parseFloat(e.target.value))}
                                disabled={loading || !weeklyThresholdEnabled}
                            />
                            <input
                                type="number"
                                min="10"
                                max="100"
                                value={weeklyThreshold}
                                onChange={(e) => setWeeklyThreshold(parseFloat(e.target.value))}
                                disabled={loading || !weeklyThresholdEnabled}
                            />
                            <span className="unit">%</span>
                        </div>
                        <label htmlFor="weekly-limit">Weekly token limit (fallback only)</label>
                        <input
                            id="weekly-limit"
                            type="number"
                            placeholder="e.g. 900000000 — leave blank if unknown"
                            value={weeklyLimit}
                            onChange={(e) => setWeeklyLimit(e.target.value)}
                            disabled={loading}
                        />
                    </div>

                    <button
                        className="btn btn-primary"
                        onClick={handleSaveThresholds}
                        disabled={loading}
                    >
                        Save thresholds
                    </button>

                    {message && (
                        <div
                            className={`message ${message.startsWith('✅') ? 'success' : 'error'}`}
                        >
                            {message.replace(/^[✅❌]\s*/, '')}
                        </div>
                    )}
                </div>
            </div>
        </>
    );
};

export default Controls;
