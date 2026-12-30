import React from 'react';
import '../styles/dashboard.css';
import { getUsageIndicatorColor } from '../utils/statusColor';
import { isAuthoritative, usageSourceDetail } from '../utils/usageSource';

interface DashboardProps {
    status: any;
}

const statusColor = (percent: number, threshold: number) => {
    if (percent < 0) return 'var(--text-tertiary)';
    if (percent >= threshold) return 'var(--danger)';
    if (percent >= threshold * 0.8) return 'var(--warning)';
    return 'var(--success)';
};

const formatPercent = (percent: number) => (percent < 0 ? '—' : `${percent.toFixed(1)}%`);

const formatResetTime = (iso?: string) => {
    if (!iso) return null;
    return new Date(iso).toLocaleString(undefined, {
        weekday: 'short',
        hour: '2-digit',
        minute: '2-digit',
    });
};

// Pace verdicts map to the same semantic colors as usage level, with one
// deliberate exception: 'underused' is informational, not a problem, so it
// reads as accent rather than warning. Unused quota expiring is worth
// surfacing but it is not a failure state.
const PACE_STYLE: Record<string, { color: string; icon: string }> = {
    exhausted: { color: 'var(--danger)', icon: '■' },
    fast: { color: 'var(--warning)', icon: '▲' },
    on_track: { color: 'var(--success)', icon: '●' },
    underused: { color: 'var(--accent)', icon: '○' },
    idle: { color: 'var(--text-tertiary)', icon: '○' },
    unknown: { color: 'var(--text-tertiary)', icon: '·' },
};

// PaceRow renders burn-rate guidance beneath a usage bar. Renders nothing
// without a verdict — an absent pace means "not enough history to say", and
// inventing a placeholder would misrepresent that as a measurement.
const PaceRow: React.FC<{ pace?: any }> = ({ pace }) => {
    if (!pace?.verdict) return null;
    const style = PACE_STYLE[pace.verdict] || PACE_STYLE.unknown;

    return (
        <div className="pace-row">
            <span className="pace-icon" style={{ color: style.color }}>
                {style.icon}
            </span>
            <span className="pace-advice">{pace.advice}</span>
            {pace.burn_rate_known && (
                <span className="pace-rate" title="Percentage points consumed per hour">
                    {pace.burn_rate_per_hour >= 0 ? '+' : ''}
                    {pace.burn_rate_per_hour.toFixed(1)}/hr
                </span>
            )}
        </div>
    );
};

const UsageCard: React.FC<{
    label: string;
    sub: string;
    percent: number;
    threshold: number;
    tokens: number;
    resetAt?: string;
    pace?: any;
}> = ({ label, sub, percent, threshold, tokens, resetAt, pace }) => {
    const clamped = Math.max(0, Math.min(percent, 100));
    const color = statusColor(percent, threshold);
    const reset = formatResetTime(resetAt);

    return (
        <div className="card usage-card">
            <div className="usage-card-top">
                <div>
                    <div className="usage-card-label">{label}</div>
                    <div className="usage-card-sub">{sub}</div>
                </div>
                <div className="usage-card-percent" style={{ color }}>
                    {formatPercent(percent)}
                </div>
            </div>

            <div className="usage-bar" style={{ marginTop: 14 }}>
                <div
                    className="usage-bar-fill"
                    style={{ width: `${clamped}%`, background: color }}
                />
            </div>

            <div className="usage-card-footer">
                <span>{tokens.toLocaleString()} tokens</span>
                <span>{reset ? `Resets ${reset}` : `Threshold ${threshold}%`}</span>
            </div>

            <PaceRow pace={pace} />
        </div>
    );
};

const Dashboard: React.FC<DashboardProps> = ({ status }) => {
    if (!status) {
        return <div className="empty-state">Loading…</div>;
    }

    const indicatorColor = getUsageIndicatorColor(
        status.session_usage_percent ?? -1,
        status.session_threshold_percentage ?? 70,
        status.weekly_usage_percent ?? -1,
        status.weekly_threshold_percentage ?? 70
    );

    return (
        <>
            <div className="page-section">
                <div className="usage-indicator-header">
                    <span className={`dot ${indicatorColor}`} />
                    <span className="usage-indicator-title">Overall Usage Health</span>
                </div>
                <div className="cards-row">
                    <UsageCard
                        label="Session"
                        sub="5-hour rolling window"
                        percent={status.session_usage_percent ?? -1}
                        threshold={status.session_threshold_percentage ?? 70}
                        tokens={status.session_tokens_used ?? 0}
                        resetAt={status.session_next_expiry}
                        pace={status.session_pace}
                    />
                    <UsageCard
                        label="Weekly"
                        sub="7-day rolling window"
                        percent={status.weekly_usage_percent ?? -1}
                        threshold={status.weekly_threshold_percentage ?? 70}
                        tokens={status.weekly_tokens_used ?? 0}
                        resetAt={status.weekly_next_expiry}
                        pace={status.weekly_pace}
                    />
                </div>
            </div>

            {status.oauth_error && (
                <div className="page-section">
                    <div className={`error-banner${status.oauth_reauth_required ? ' reauth' : ''}`}>
                        <strong>
                            {status.oauth_reauth_required
                                ? 'Sign-in required:'
                                : 'Live usage unavailable:'}
                        </strong>{' '}
                        {status.oauth_error}
                        <br />
                        <small>
                            {status.oauth_reauth_required ? (
                                <>
                                    Run <code>/login</code> in Claude Code to sign in again.
                                </>
                            ) : (
                                'Showing the local estimate meanwhile; this usually clears itself on the next check.'
                            )}
                        </small>
                    </div>
                </div>
            )}

            <div className="page-section">
                <div className="section-title">System</div>
                <div className="card">
                    <div className="stat-row">
                        <span className="stat-label">Data source</span>
                        <span
                            className={`badge ${isAuthoritative(status.usage_source) ? 'badge-success' : 'badge-warning'}`}
                        >
                            {usageSourceDetail(status.usage_source)}
                        </span>
                    </div>
                    <div className="stat-row">
                        <span className="stat-label">Gateway</span>
                        <span
                            className={`badge ${status.is_blocked ? 'badge-danger' : 'badge-success'}`}
                        >
                            {status.is_blocked ? 'Blocked' : 'Open'}
                        </span>
                    </div>
                    <div className="stat-row">
                        <span className="stat-label">Session threshold</span>
                        <span className="stat-value">{status.session_threshold_percentage}%</span>
                    </div>
                    <div className="stat-row">
                        <span className="stat-label">Weekly threshold</span>
                        <span className="stat-value">{status.weekly_threshold_percentage}%</span>
                    </div>
                    {status.last_scan && (
                        <div className="stat-row">
                            <span className="stat-label">Last scan</span>
                            <span className="stat-value">
                                {new Date(status.last_scan).toLocaleTimeString()}
                            </span>
                        </div>
                    )}
                </div>
            </div>
        </>
    );
};

export default Dashboard;
