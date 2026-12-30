import {
    app,
    BrowserWindow,
    Menu,
    ipcMain,
    Tray,
    nativeImage,
    screen,
    Notification,
} from 'electron';
import path from 'path';
import * as api from './apiClient';
import { renderGaugeIcon } from './trayIcon';

let mainWindow: BrowserWindow | null = null;
let trayWindow: BrowserWindow | null = null;
let tray: Tray | null = null;

// Single-instance lock: without this, launching the app again (a stray
// double-click, a login item re-running after the previous instance
// wasn't fully quit, a deploy script starting a fresh build without
// stopping the old one first) silently runs two full Electron processes
// side by side — two tray icons, two dashboards, each polling the backend
// independently. Hit live: an earlier build left running for hours picked
// up a stale cached task list, and starting a fresh instance to get
// correct data (rather than restarting the existing one) produced exactly
// that "2 task apps" symptom. requestSingleInstanceLock() must be called
// as early as possible, before any other startup work — a losing second
// instance calls app.quit() here and does nothing else; Electron treats
// that as exiting before 'ready' ever fires, so none of the ready-time
// setup below runs for it.
const gotSingleInstanceLock = app.requestSingleInstanceLock();
if (!gotSingleInstanceLock) {
    app.quit();
} else {
    app.on('second-instance', () => {
        // Someone tried to launch another instance — surface the existing
        // one instead of allowing a second to run alongside it.
        if (trayWindow) {
            trayWindow.show();
            trayWindow.focus();
        } else if (mainWindow) {
            if (mainWindow.isMinimized()) mainWindow.restore();
            mainWindow.show();
            mainWindow.focus();
        }
    });
}

// Threshold-crossing notifications fire at these fixed milestones only —
// not every 5% increment (too noisy for a background monitor most users
// only glance at a few times a day).
const NOTIFICATION_MILESTONES = [25, 50, 75, 100];

// Per-axis: which milestones have already fired for the *current* usage
// window. Cleared when a new window starts (detected as percent dropping
// below the previous reading — a real reset, not just noise, since usage
// only otherwise climbs monotonically within a window).
let sessionFiredMilestones = new Set<number>();
let weeklyFiredMilestones = new Set<number>();
let lastSessionPercent = -1;
let lastWeeklyPercent = -1;

// `electron-is-dev`'s isDev is true for ANY unpackaged `electron .` run —
// including a production-style launch (e.g. from a login item after a
// reboot, with no dev server running). Using it here would make the app
// try to load localhost:3000 and show nothing. SPOTUSAGE_DEV is explicit:
// set by `npm run electron-dev` only, never implied by "unpackaged."
const isDevServer = process.env.SPOTUSAGE_DEV === 'true';

function rendererBaseUrl(): string {
    return isDevServer
        ? 'http://localhost:3000'
        : `file://${path.join(__dirname, '../build/index.html')}`;
}

function createWindow() {
    if (mainWindow) {
        mainWindow.show();
        mainWindow.focus();
        return;
    }

    mainWindow = new BrowserWindow({
        width: 1200,
        height: 800,
        minWidth: 800,
        minHeight: 600,
        webPreferences: {
            preload: path.join(__dirname, 'preload.js'),
            nodeIntegration: false,
            contextIsolation: true,
        },
        icon: path.join(__dirname, '../assets/icon.png'),
    });

    mainWindow.loadURL(rendererBaseUrl());

    // isDev (electron-is-dev) is true for ANY unpackaged `electron .` run,
    // not just genuine debug sessions — it was forcing DevTools open on
    // every normal launch. Gate behind an explicit opt-in instead.
    if (process.env.SPOTUSAGE_DEBUG === 'true') {
        mainWindow.webContents.openDevTools();
    }

    mainWindow.on('closed', () => {
        mainWindow = null;
    });

    createAppMenu();
}

function createAppMenu() {
    const template: any[] = [
        {
            label: 'File',
            submenu: [
                {
                    label: 'Exit',
                    accelerator: 'CmdOrCtrl+Q',
                    click: () => app.quit(),
                },
            ],
        },
        {
            label: 'Edit',
            submenu: [
                { role: 'undo' },
                { role: 'redo' },
                { type: 'separator' },
                { role: 'cut' },
                { role: 'copy' },
                { role: 'paste' },
            ],
        },
    ];
    Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}

// --- Menu bar (Tray) popover ------------------------------------------------
//
// Native Electron Menu (Tray.setContextMenu) only renders plain OS-styled
// text items — no circular progress rings, no custom layout. Every rich
// menu-bar app (Bartender, Stats, iStat Menus, and the Battery/Trend Micro
// panels this was modeled on) uses the same trick instead: a frameless,
// transparent BrowserWindow positioned under the tray icon, shown/hidden
// like a popover. That's what trayWindow is.
const TRAY_WINDOW_WIDTH = 340;
// 420 was sized for the original usage+status+one-job layout. Since then
// this popover gained a "Last Synced" status row and a "+N more queued"
// line (multi-job priority queue) — both silently clipped off-screen at
// 420, since .app has overflow:hidden. Bumped with headroom for future
// small additions; the CSS-side overflow-y:auto (tray.css) is the real
// safety net so a future content increase degrades to a scrollbar instead
// of silent clipping again.
const TRAY_WINDOW_HEIGHT = 560;
// Floor for the dynamic resize below — small enough to fit the
// usage+status sections alone (the one thing always rendered), large
// enough that the window never collapses to something visually broken if
// a resize report ever arrives before layout has settled.
const TRAY_WINDOW_MIN_HEIGHT = 260;

function createTrayWindow() {
    trayWindow = new BrowserWindow({
        width: TRAY_WINDOW_WIDTH,
        height: TRAY_WINDOW_HEIGHT,
        show: false,
        frame: false,
        fullscreenable: false,
        resizable: false,
        movable: false,
        transparent: true,
        hasShadow: true,
        skipTaskbar: true,
        alwaysOnTop: true,
        webPreferences: {
            preload: path.join(__dirname, 'preload.js'),
            nodeIntegration: false,
            contextIsolation: true,
        },
    });

    trayWindow.loadURL(`${rendererBaseUrl()}#/tray`);
    trayWindow.setVisibleOnAllWorkspaces(true, { visibleOnFullScreen: true });

    // Standard popover UX: dismiss on click-away. Skip this when the debug
    // flag is on — DevTools stealing focus would otherwise close the
    // popover instantly, making it unusable while iterating on the UI.
    trayWindow.on('blur', () => {
        if (process.env.SPOTUSAGE_DEBUG !== 'true') {
            trayWindow?.hide();
        }
    });
}

function positionTrayWindow() {
    if (!tray || !trayWindow) return;

    const trayBounds = tray.getBounds();
    const display = screen.getDisplayNearestPoint({ x: trayBounds.x, y: trayBounds.y });

    // Center the popover under the tray icon, clamped to stay on-screen —
    // matters near the right edge, where the tray icon can be close to it.
    let x = Math.round(trayBounds.x + trayBounds.width / 2 - TRAY_WINDOW_WIDTH / 2);
    x = Math.max(
        display.workArea.x + 4,
        Math.min(x, display.workArea.x + display.workArea.width - TRAY_WINDOW_WIDTH - 4)
    );
    let y = Math.round(trayBounds.y + trayBounds.height + 4);
    // Clamp so the popover's bottom edge can't run off-screen on a shorter
    // display (external monitors, small laptop screens) — same clamping
    // idea as the x-axis above, just not previously applied to y. Uses the
    // window's actual current height, not the fixed TRAY_WINDOW_HEIGHT
    // constant, since the dynamic content-based resize (tray-resize IPC
    // handler) can leave it shorter than that on a typical day.
    const currentHeight = trayWindow.getSize()[1];
    y = Math.min(y, display.workArea.y + display.workArea.height - currentHeight - 4);

    trayWindow.setPosition(x, y, false);
}

function toggleTrayWindow() {
    if (!trayWindow) return;
    if (trayWindow.isVisible()) {
        trayWindow.hide();
        return;
    }
    positionTrayWindow();
    trayWindow.show();
    trayWindow.focus();
}

function createTray() {
    try {
        // Placeholder gray rings until the first real status fetch resolves —
        // createTray() itself must stay synchronous (renderGaugeIcon is async).
        tray = new Tray(nativeImage.createEmpty());
        tray.setToolTip('SpotUsage — Claude usage monitor');
        tray.on('click', toggleTrayWindow);
    } catch (err) {
        console.error('[spotusage] createTray() failed — menu bar icon will be unavailable:', err);
        return;
    }

    refreshTrayTitle();
    setInterval(refreshTrayTitle, 10_000);
}

// trayGaugeFailureStreak counts consecutive renderGaugeIcon failures so the
// log distinguishes a one-off hiccup from a persistently frozen gauge.
let trayGaugeFailureStreak = 0;

async function refreshTrayTitle() {
    if (!tray) return;
    try {
        const status = await api.getStatus();
        const sPct =
            status.session_usage_percent >= 0
                ? `${Math.round(status.session_usage_percent)}%`
                : '—';
        const wPct =
            status.weekly_usage_percent >= 0 ? `${Math.round(status.weekly_usage_percent)}%` : '—';

        // Check for threshold-crossing notifications (5% increments)
        checkThresholdCrossings(status.session_usage_percent, status.weekly_usage_percent);

        // Check for attention-needed cron jobs — checks ALL active jobs in
        // the priority queue (not just the first one found), so the 🟠
        // indicator fires if any queued job needs input, not only the
        // top-priority one.
        let attentionPrefix = '';
        try {
            const response = await fetch('http://localhost:8000/api/cron/jobs');
            if (response.ok) {
                const jobs = await response.json();
                const activeJobs = jobs.filter(
                    (j: any) =>
                        [
                            'running',
                            'sleeping',
                            'queued',
                            'waiting_permission',
                            'waiting_input',
                        ].includes(j.status) && j.total_tasks > 0
                );
                const attentionChecks = await Promise.all(
                    activeJobs.map(async (job: any) => {
                        try {
                            const tasksResponse = await fetch(
                                `http://localhost:8000/api/cron/jobs/${job.id}/tasks`
                            );
                            if (!tasksResponse.ok) return false;
                            const tasks = await tasksResponse.json();
                            return tasks.some(
                                (t: any) =>
                                    t.attention_needed ||
                                    t.status === 'waiting_permission' ||
                                    t.status === 'waiting_input'
                            );
                        } catch {
                            return false;
                        }
                    })
                );
                if (attentionChecks.some(Boolean)) {
                    attentionPrefix = '🟠 ';
                }
            }
        } catch {
            // Silently ignore cron job lookup failures
        }

        // The tray icon itself is now two concentric rings (session = outer,
        // weekly = inner) with both percentages baked in as stacked text —
        // NSStatusItem titles can't do multi-line text, so the numbers live
        // in the bitmap alongside the rings rather than in setTitle().
        // A failed gauge render used to be logged and otherwise ignored, which
        // left the PREVIOUS bitmap on screen indefinitely — the numbers are
        // baked into the image, so a stale icon silently reports stale
        // percentages with no visual cue that it's frozen. Reported live as a
        // tray icon stuck at 12% while the real session usage was 23%.
        //
        // On failure we now fall back to putting the real numbers in the tray
        // title, which is plain text and cannot get stuck the way a cached
        // bitmap can. A wrong-but-visible gauge beside correct text is
        // self-evidently degraded; a wrong gauge alone is indistinguishable
        // from a working one.
        let gaugeRendered = false;
        try {
            const icon = await renderGaugeIcon(
                status.session_usage_percent,
                status.session_threshold_percentage,
                status.weekly_usage_percent,
                status.weekly_threshold_percentage
            );
            tray.setImage(icon);
            gaugeRendered = true;
            trayGaugeFailureStreak = 0;
        } catch (err) {
            trayGaugeFailureStreak++;
            console.error(
                `[spotusage] tray gauge render failed (${trayGaugeFailureStreak} consecutive):`,
                err
            );
        }

        // Title normally carries only the attention flag — everything else is
        // in the icon. When the icon is stale, it carries the numbers too.
        tray.setTitle(
            gaugeRendered ? attentionPrefix.trim() : `${attentionPrefix}${sPct}·${wPct}`.trim()
        );
        tray.setToolTip(
            `Session ${sPct} (threshold ${status.session_threshold_percentage}%) · Weekly ${wPct} (threshold ${status.weekly_threshold_percentage}%)`
        );
    } catch {
        try {
            const icon = await renderGaugeIcon(-1, 100, -1, 100);
            tray.setImage(icon);
        } catch {
            // Keep whatever icon was last successfully rendered.
        }
        tray.setTitle('offline');
    }
}

function checkThresholdCrossings(sessionPercent: number, weeklyPercent: number) {
    checkAxisMilestones(
        sessionPercent,
        lastSessionPercent,
        sessionFiredMilestones,
        'Session',
        '5-hour'
    );
    lastSessionPercent = sessionPercent;

    checkAxisMilestones(weeklyPercent, lastWeeklyPercent, weeklyFiredMilestones, 'Weekly', '7-day');
    lastWeeklyPercent = weeklyPercent;
}

// Fires one notification per milestone in NOTIFICATION_MILESTONES the first
// time `percent` reaches or passes it, per axis. `fired` is mutated in
// place (the caller's per-axis Set) rather than returned, since two axes
// need independent state and this is called once per axis per poll tick.
function checkAxisMilestones(
    percent: number,
    lastPercent: number,
    fired: Set<number>,
    axisLabel: string,
    windowLabel: string
) {
    if (percent < 0) return; // unknown reading — nothing to compare yet

    // A drop from the last reading (5h/7d window rolled over to a fresh
    // one) means today's milestones no longer apply to what's now a new
    // measurement period.
    if (lastPercent >= 0 && percent < lastPercent) {
        fired.clear();
    }

    for (const milestone of NOTIFICATION_MILESTONES) {
        if (percent >= milestone && !fired.has(milestone)) {
            fired.add(milestone);
            // Only notify for milestones we didn't just silently adopt on
            // the very first reading (lastPercent < 0) — otherwise a
            // restart with usage already at 60% would immediately fire the
            // 50% notification for no new reason.
            if (lastPercent >= 0) {
                try {
                    const notification = new Notification({
                        title: `🔴 ${axisLabel} usage at ${milestone}%`,
                        body: `${axisLabel} usage has reached ${milestone}% of your ${windowLabel} limit`,
                        silent: false,
                    });
                    notification.show();
                } catch (err) {
                    console.error(
                        `Failed to show ${axisLabel.toLowerCase()} milestone notification:`,
                        err
                    );
                }
            }
        }
    }
}

// --- IPC ---------------------------------------------------------------
// Each of these forwards to the backend REST API (see apiClient.ts) and
// mirrors a channel preload.ts exposes via contextBridge. The renderer
// never talks to the backend directly — contextIsolation is on, so this
// main-process hop is the only path.
function registerIpcHandlers() {
    ipcMain.handle('get-config', () => api.getConfig());
    ipcMain.handle('update-config', (_event, config) => api.updateConfig(config));
    ipcMain.handle('get-status', () => api.getStatus());
    ipcMain.handle('get-usage', () => api.getUsage());
    ipcMain.handle('force-usage-refresh', () => api.forceUsageRefresh());
    ipcMain.handle('start-gateway', () => api.startGateway());
    ipcMain.handle('stop-gateway', () => api.stopGateway());
    ipcMain.handle('get-cron-jobs', () => api.getCronJobs());
    ipcMain.handle('get-cron-tasks', (_event, jobId: string) => api.getCronTasks(jobId));
    ipcMain.handle('reorder-cron-job', (_event, jobId: string, direction: 'up' | 'down') =>
        api.reorderCronJob(jobId, direction)
    );
    ipcMain.handle('delete-cron-job', (_event, jobId: string) => api.deleteCronJob(jobId));
    ipcMain.handle('get-provider-usage', (_event, days: number) => api.getProviderUsage(days));

    ipcMain.handle('open-dashboard', () => {
        trayWindow?.hide();
        createWindow();
    });
    ipcMain.handle('quit-app', () => app.quit());
    ipcMain.handle('close-tray-popover', () => trayWindow?.hide());

    // Right-sizes the tray popover to its actual rendered content instead
    // of the fixed TRAY_WINDOW_HEIGHT — that fixed height was sized for the
    // largest possible content (all sections + a queued job), so on a
    // typical day (no active job, nothing queued) the window was taller
    // than its content, leaving a visible gap between the footer buttons
    // and the window's bottom edge. TrayPopover.tsx reports its real
    // content height via ResizeObserver on every content change.
    ipcMain.on('tray-resize', (_event, contentHeight: number) => {
        if (!trayWindow) return;
        const clamped = Math.max(
            TRAY_WINDOW_MIN_HEIGHT,
            Math.min(Math.ceil(contentHeight), TRAY_WINDOW_HEIGHT)
        );
        const [currentWidth, currentHeight] = trayWindow.getSize();
        if (currentHeight === clamped) return;
        trayWindow.setSize(currentWidth, clamped, false);
        // Height changed out from under positionTrayWindow's earlier
        // calculation (which assumed TRAY_WINDOW_HEIGHT) — reposition so
        // the popover stays anchored under the tray icon rather than
        // drifting as it shrinks/grows.
        positionTrayWindow();
    });
}

app.on('ready', () => {
    // Belt and suspenders alongside the app.quit() call above: if this
    // instance lost the single-instance lock, do no further setup at all
    // (no tray, no windows, no IPC handlers) even if 'ready' still fires
    // before the quit takes effect.
    if (!gotSingleInstanceLock) {
        return;
    }

    // Only meaningful when run unpackaged (`electron .`) — a built .app
    // picks up assets/icon.icns from Info.plist automatically. app.dock is
    // undefined on Windows/Linux, hence the guard.
    if (process.platform === 'darwin' && app.dock) {
        app.dock.setIcon(path.join(__dirname, '../assets/icon.png'));
    }

    registerIpcHandlers();
    createTrayWindow();
    createTray();
    // Menu-bar-first app: don't auto-open the full dashboard on launch,
    // same convention as Bartender/Stats/etc. — "Open Dashboard" in the
    // popover opens it on demand.
});

app.on('window-all-closed', () => {
    // Never quit on the main window closing — the tray keeps the app
    // alive, same as every other menu-bar-resident app. Only an explicit
    // Quit (menu, or the popover's Quit button) exits.
});

app.on('activate', () => {
    if (mainWindow === null) {
        createWindow();
    }
});
