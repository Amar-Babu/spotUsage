import React, { useEffect, useState, useCallback, useRef } from 'react';
import '../styles/tray.css';
import { getUsageIndicatorColor } from '../utils/statusColor';
import { isAuthoritative, usageSourceDetail } from '../utils/usageSource';

// "Mon 3:00 PM" — local day + time a reset lands, shown next to the countdown.
const formatResetClock = (iso: string | undefined): string | null => {
    if (!iso) return null;
    const d = new Date(iso);
    if (isNaN(d.getTime())) return null;
    return d.toLocaleString(undefined, { weekday: 'short', hour: 'numeric', minute: '2-digit' });
};

// "2h 14m" / "14m 32s" / "32s" — ticks down to the second so it doesn't
// look frozen between the 5s status polls.
const formatCountdown = (iso: string | undefined, now: number): string | null => {
    if (!iso) return null;
    const diff = new Date(iso).getTime() - now;
    if (diff <= 0) return 'now';
    const hours = Math.floor(diff / 3_600_000);
    const mins = Math.floor((diff % 3_600_000) / 60_000);
    const secs = Math.floor((diff % 60_000) / 1000);
    if (hours > 0) return `${hours}h ${mins}m`;
    if (mins > 0) return `${mins}m ${secs}s`;
    return `${secs}s`;
};

// "just now" / "42s ago" / "3m ago" / "1h 5m ago" — how long since the
// backend last actually refreshed usage data (status.last_scan), so a
// user staring at a stale "estimated" percentage (e.g. during an OAuth
// rate-limit window) can tell it's stale rather than assuming it's live.
const formatAgo = (iso: string | undefined, now: number): string | null => {
    if (!iso) return null;
    const diff = now - new Date(iso).getTime();
    if (diff < 0) return 'just now';
    if (diff < 5_000) return 'just now';
    const secs = Math.floor(diff / 1000);
    if (secs < 60) return `${secs}s ago`;
    const mins = Math.floor(secs / 60);
    if (mins < 60) return `${mins}m ago`;
    const hours = Math.floor(mins / 60);
    return `${hours}h ${mins % 60}m ago`;
};

const TrayPopover: React.FC = () => {
    const [status, setStatus] = useState<any>(null);
    const [now, setNow] = useState(Date.now());
    const [refreshing, setRefreshing] = useState(false);
    const [refreshError, setRefreshError] = useState<string | null>(null);
    const refreshErrorTimeoutRef = useRef<NodeJS.Timeout | null>(null);
    const rootRef = useRef<HTMLDivElement>(null);

    const load = useCallback(async () => {
        try {
            const statusResult = await (window as any).api.getStatus();
            setStatus(statusResult);
        } catch (err) {
            console.error('Failed to load:', err);
        }
    }, []);

    // Force-refresh usage from Anthropic directly (bypassing the normal
    // 5-minute cache) rather than just re-reading whatever the backend
    // already has cached — same "refresh usage now" action as the
    // dashboard's Controls tab, surfaced here since the popover is often
    // the faster thing to glance at.
    const handleRefresh = async () => {
        setRefreshing(true);
        // Clear any previous error when starting a new refresh
        setRefreshError(null);
        if (refreshErrorTimeoutRef.current) {
            clearTimeout(refreshErrorTimeoutRef.current);
            refreshErrorTimeoutRef.current = null;
        }

        try {
            const statusResult = await (window as any).api.forceUsageRefresh();
            setStatus(statusResult);
        } catch (err) {
            console.error('Failed to force-refresh:', err);

            // Parse error message to show user-friendly feedback
            const errorMessage = err instanceof Error ? err.message : String(err);
            let userMessage = 'Refresh failed — try again shortly';

            // Check for 429 rate-limit response
            if (errorMessage.includes('429')) {
                userMessage = 'Refreshed recently — try again in a few seconds';
            }

            setRefreshError(userMessage);

            // Auto-clear error after 4 seconds
            refreshErrorTimeoutRef.current = setTimeout(() => {
                setRefreshError(null);
                refreshErrorTimeoutRef.current = null;
            }, 4000);
        } finally {
            setRefreshing(false);
        }
    };

    useEffect(() => {
        load();
        const interval = setInterval(load, 5000);
        return () => clearInterval(interval);
    }, [load]);

    useEffect(() => {
        const tick = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(tick);
    }, []);

    // Cleanup timeout on unmount
    useEffect(() => {
        return () => {
            if (refreshErrorTimeoutRef.current) {
                clearTimeout(refreshErrorTimeoutRef.current);
            }
        };
    }, []);

    // Report actual rendered content height to the main process so it can
    // right-size the (fixed-height-by-default) Electron window instead of
    // leaving a gap below the footer on days with less content (no active
    // job, nothing queued) — see main.ts's 'tray-resize' handler.
    useEffect(() => {
        const el = rootRef.current;
        if (!el || !(window as any).api?.resizeTrayWindow) return;
        const observer = new ResizeObserver((entries) => {
            for (const entry of entries) {
                (window as any).api.resizeTrayWindow(entry.contentRect.height);
            }
        });
        observer.observe(el);
        return () => observer.disconnect();
    }, [status]);

    if (!status) return <div className="app">Loading...</div>;

    const getSessionStatus = () => {
        const percent = status.session_usage_percent;
        const threshold = status.session_threshold_percentage;
        if (percent >= threshold) return { label: 'Session Paused', color: 'red' };
        if (percent >= threshold * 0.8) return { label: 'Session Near Limit', color: 'orange' };
        return { label: 'Session OK', color: 'green' };
    };

    const getWeeklyStatus = () => {
        const percent = status.weekly_usage_percent;
        const threshold = status.weekly_threshold_percentage;
        if (percent >= threshold) return { label: 'Weekly Paused', color: 'red' };
        if (percent >= threshold * 0.8) return { label: 'Weekly Near Limit', color: 'orange' };
        return { label: 'Weekly OK', color: 'green' };
    };

    const sessionStatus = getSessionStatus();
    const weeklyStatus = getWeeklyStatus();
    const indicatorColor = getUsageIndicatorColor(
        status.session_usage_percent,
        status.session_threshold_percentage,
        status.weekly_usage_percent,
        status.weekly_threshold_percentage
    );

    return (
        <div className="app" ref={rootRef}>
            {/* Usage Section */}
            <div className="section">
                <div className="usage-indicator-row">
                    <span className={`usage-indicator-dot ${indicatorColor}`} />
                    <span className="usage-indicator-label">Usage Status</span>
                </div>
                <div className="usage-item">
                    <div className="usage-info">
                        <div className="usage-label">Session Usage</div>
                        <div className="usage-percent">
                            {Math.round(status.session_usage_percent)}%
                        </div>
                    </div>
                    <div className={`usage-bar ${sessionStatus.color}`}>
                        <div
                            className="usage-fill"
                            style={{ width: `${status.session_usage_percent}%` }}
                        />
                    </div>
                    <div className="usage-reset">
                        <span>
                            {status.is_blocked && status.session_resume_at
                                ? `Paused — resumes in ${formatCountdown(status.session_resume_at, now)}`
                                : status.session_next_expiry
                                  ? `Resets in ${formatCountdown(status.session_next_expiry, now)}`
                                  : 'No reset scheduled'}
                        </span>
                        {!status.is_blocked && status.session_next_expiry && (
                            <span className="usage-reset-clock">
                                {formatResetClock(status.session_next_expiry)}
                            </span>
                        )}
                    </div>
                </div>

                <div className="usage-item">
                    <div className="usage-info">
                        <div className="usage-label">Weekly Usage</div>
                        <div className="usage-percent">
                            {Math.round(status.weekly_usage_percent)}%
                        </div>
                    </div>
                    <div className={`usage-bar ${weeklyStatus.color}`}>
                        <div
                            className="usage-fill"
                            style={{ width: `${status.weekly_usage_percent}%` }}
                        />
                    </div>
                    <div className="usage-reset">
                        <span>
                            {status.is_blocked && status.weekly_resume_at
                                ? `Paused — resumes in ${formatCountdown(status.weekly_resume_at, now)}`
                                : status.weekly_next_expiry
                                  ? `Resets in ${formatCountdown(status.weekly_next_expiry, now)}`
                                  : 'No reset scheduled'}
                        </span>
                        {!status.is_blocked && status.weekly_next_expiry && (
                            <span className="usage-reset-clock">
                                {formatResetClock(status.weekly_next_expiry)}
                            </span>
                        )}
                    </div>
                </div>
            </div>

            {/* OAuth Error Alert */}
            {status.oauth_error && (
                <>
                    <div className="divider" />
                    <div className="section">
                        <div
                            className={`error-alert${status.oauth_reauth_required ? ' reauth' : ''}`}
                        >
                            <span className="error-icon">
                                {status.oauth_reauth_required ? '⚠' : 'ⓘ'}
                            </span>
                            <div className="error-content">
                                <strong>
                                    {status.oauth_reauth_required
                                        ? 'Sign-in required'
                                        : 'Live usage unavailable'}
                                </strong>
                                <div className="error-message">{status.oauth_error}</div>
                                <div className="error-hint">
                                    {status.oauth_reauth_required ? (
                                        <>
                                            Run <code>/login</code> in Claude Code
                                        </>
                                    ) : (
                                        'Using local estimate'
                                    )}
                                </div>
                            </div>
                        </div>
                    </div>
                </>
            )}

            {/* Divider */}
            <div className="divider" />

            {/* Status */}
            <div className="section">
                <div className="status-item status-item-with-action">
                    <div className="status-sync-info">
                        <span className="status-label">Last Synced</span>
                        <span
                            className="status-value"
                            title={
                                isAuthoritative(status.usage_source)
                                    ? usageSourceDetail(status.usage_source)
                                    : 'Local estimate — live sync unavailable'
                            }
                        >
                            {formatAgo(status.last_scan, now) || '—'}
                            {status.usage_source && !isAuthoritative(status.usage_source)
                                ? ' (estimated)'
                                : ''}
                        </span>
                    </div>
                    <button
                        className="btn btn-refresh-inline"
                        onClick={handleRefresh}
                        disabled={refreshing}
                        title="Refresh usage now (bypasses the normal 5-minute cache)"
                    >
                        <span className={refreshing ? 'spin' : ''}>⟳</span>
                        <span> Refresh</span>
                    </button>
                </div>
                {refreshError && <div className="refresh-error-message">{refreshError}</div>}
            </div>

            {/* Footer */}
            <div className="divider" />
            <div className="footer">
                <button
                    className="btn btn-primary"
                    onClick={() => (window as any).api.openDashboard()}
                >
                    Dashboard
                </button>
                <button className="btn btn-danger" onClick={() => (window as any).api.quitApp()}>
                    Quit
                </button>
            </div>
        </div>
    );
};

export default TrayPopover;
