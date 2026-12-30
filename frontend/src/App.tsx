import React, { useState, useEffect } from 'react';
import Dashboard from './components/Dashboard';
import Connect from './components/Connect';
import Jobs from './components/Jobs';
import Controls from './components/Controls';
import Providers from './components/Providers';
import Settings from './components/Settings';
import TrayPopover from './components/TrayPopover';
import { isAuthoritative, usageSourceLabel } from './utils/usageSource';
import './styles/app.css';

type Tab = 'overview' | 'connect' | 'jobs' | 'controls' | 'providers' | 'settings';

const App: React.FC = () => {
    // The tray popover (frameless BrowserWindow, see electron/main.ts
    // createTrayWindow) loads this same bundle with #/tray — one webpack
    // entry point serves both windows instead of needing a second CRA build.
    if (window.location.hash === '#/tray') {
        return <TrayPopover />;
    }

    return <MainApp />;
};

const NAV: { id: Tab; label: string; icon: string }[] = [
    { id: 'overview', label: 'Overview', icon: '◧' },
    { id: 'connect', label: 'Connect', icon: '⌁' },
    { id: 'jobs', label: 'Jobs', icon: '▤' },
    { id: 'controls', label: 'Thresholds', icon: '◒' },
    { id: 'providers', label: 'Providers', icon: '⇄' },
    { id: 'settings', label: 'Settings', icon: '⚙' },
];

const MainApp: React.FC = () => {
    const [activeTab, setActiveTab] = useState<Tab>('overview');
    const [status, setStatus] = useState<any>(null);
    const [jobs, setJobs] = useState<any[]>([]);
    const [refreshing, setRefreshing] = useState(false);

    const load = async () => {
        try {
            const [s, j] = await Promise.all([
                (window as any).api.getStatus(),
                (window as any).api.getCronJobs().catch(() => []),
            ]);
            setStatus(s);
            setJobs(j || []);
        } catch (err) {
            console.error('Failed to load status:', err);
        }
    };

    useEffect(() => {
        load();
        const interval = setInterval(load, 5000);
        return () => clearInterval(interval);
    }, []);

    const handleManualRefresh = async () => {
        setRefreshing(true);
        try {
            await load();
        } finally {
            setRefreshing(false);
        }
    };

    const activeJobsCount = jobs.filter((j: any) =>
        ['running', 'sleeping', 'queued', 'waiting_permission', 'waiting_input'].includes(j.status)
    ).length;

    // Reorder returns the full re-ordered job list in one round-trip (see
    // handleReorderCronJob, backend/api.go) — apply it directly instead of
    // waiting for the next 5s poll, so the UI reflects the move immediately.
    const handleReorder = async (jobId: string, direction: 'up' | 'down') => {
        try {
            const updated = await (window as any).api.reorderCronJob(jobId, direction);
            setJobs(updated || []);
        } catch (err) {
            console.error('Failed to reorder job:', err);
        }
    };

    const handleDeleteJob = async (jobId: string) => {
        try {
            await (window as any).api.deleteCronJob(jobId);
            setJobs((prev) => prev.filter((j) => j.id !== jobId));
        } catch (err) {
            console.error('Failed to delete job:', err);
        }
    };

    const handleClearAllJobs = async () => {
        const ids = jobs.map((j) => j.id);
        try {
            await Promise.all(ids.map((id) => (window as any).api.deleteCronJob(id)));
            setJobs([]);
        } catch (err) {
            console.error('Failed to clear jobs:', err);
            await load();
        }
    };

    const sessionDot = !status
        ? 'gray'
        : status.session_usage_percent < 0
          ? 'gray'
          : status.session_usage_percent >= status.session_threshold_percentage
            ? 'red'
            : status.session_usage_percent >= status.session_threshold_percentage * 0.8
              ? 'orange'
              : 'green';

    const gatewayDot = !status ? 'gray' : status.is_blocked ? 'red' : 'green';

    const pageInfo: Record<Tab, { title: string; desc: string }> = {
        overview: { title: 'Overview', desc: 'Live usage across your session and weekly windows' },
        connect: {
            title: 'Connect',
            desc: 'Point any Claude agent or tool at the SpotUsage gateway',
        },
        jobs: { title: 'Jobs', desc: 'Autonomous /cron tasks — pending, running, and completed' },
        controls: { title: 'Thresholds', desc: 'Configure when the gateway pauses requests' },
        providers: {
            title: 'Providers',
            desc: 'Multi-provider routing, fallback, and cost breakdown',
        },
        settings: { title: 'Settings', desc: 'Model mappings and general configuration' },
    };

    return (
        <div className="shell">
            <aside className="sidebar">
                <div className="brand">
                    <div className="brand-mark">S</div>
                    <div className="brand-text">
                        <span className="brand-name">SpotUsage</span>
                        <span className="brand-sub">Claude API Gateway</span>
                    </div>
                </div>

                <nav className="sidebar-nav">
                    {NAV.map((item) => (
                        <button
                            key={item.id}
                            className={`nav-item ${activeTab === item.id ? 'active' : ''}`}
                            onClick={() => setActiveTab(item.id)}
                        >
                            <span className="nav-icon">{item.icon}</span>
                            {item.label}
                            {item.id === 'jobs' && activeJobsCount > 0 && (
                                <span className="nav-badge">{activeJobsCount}</span>
                            )}
                        </button>
                    ))}
                </nav>

                <div className="sidebar-footer">
                    <div className="pill-row">
                        <div className="pill">
                            <span className={`dot ${sessionDot}`} />
                            Session {status ? `${Math.round(status.session_usage_percent)}%` : '—'}
                        </div>
                        <div className="pill">
                            <span className={`dot ${gatewayDot}`} />
                            Gateway {status ? (status.is_blocked ? 'blocked' : 'active') : '—'}
                        </div>
                    </div>
                </div>
            </aside>

            <div className="content">
                <header className="topbar">
                    <div>
                        <div className="topbar-title">{pageInfo[activeTab].title}</div>
                        <div className="topbar-desc">{pageInfo[activeTab].desc}</div>
                    </div>
                    <div className="topbar-actions">
                        <button
                            className="btn-icon"
                            title="Refresh now"
                            onClick={handleManualRefresh}
                            disabled={refreshing}
                        >
                            <span className={refreshing ? 'spin' : ''}>⟳</span>
                        </button>
                        <span
                            className={`badge ${isAuthoritative(status?.usage_source) ? 'badge-success' : 'badge-warning'}`}
                        >
                            {usageSourceLabel(status?.usage_source)}
                        </span>
                    </div>
                </header>

                <main className="page">
                    {activeTab === 'overview' && <Dashboard status={status} />}
                    {activeTab === 'connect' && <Connect status={status} />}
                    {activeTab === 'jobs' && (
                        <Jobs
                            jobs={jobs}
                            onReorder={handleReorder}
                            onDelete={handleDeleteJob}
                            onClearAll={handleClearAllJobs}
                        />
                    )}
                    {activeTab === 'controls' && (
                        <Controls status={status} onStatusChange={setStatus} />
                    )}
                    {activeTab === 'providers' && <Providers />}
                    {activeTab === 'settings' && <Settings />}
                </main>
            </div>
        </div>
    );
};

export default App;
