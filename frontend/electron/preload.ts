import { contextBridge, ipcRenderer } from 'electron';

// Expose safe APIs to renderer process. Every method here has a matching
// ipcMain.handle(...) registered in main.ts's registerIpcHandlers(), which
// forwards to the backend REST API (see apiClient.ts).
contextBridge.exposeInMainWorld('api', {
    getConfig: () => ipcRenderer.invoke('get-config'),
    updateConfig: (config: any) => ipcRenderer.invoke('update-config', config),
    getStatus: () => ipcRenderer.invoke('get-status'),
    getUsage: () => ipcRenderer.invoke('get-usage'),
    forceUsageRefresh: () => ipcRenderer.invoke('force-usage-refresh'),
    startGateway: () => ipcRenderer.invoke('start-gateway'),
    stopGateway: () => ipcRenderer.invoke('stop-gateway'),
    getCronJobs: () => ipcRenderer.invoke('get-cron-jobs'),
    getCronTasks: (jobId: string) => ipcRenderer.invoke('get-cron-tasks', jobId),
    reorderCronJob: (jobId: string, direction: 'up' | 'down') =>
        ipcRenderer.invoke('reorder-cron-job', jobId, direction),
    deleteCronJob: (jobId: string) => ipcRenderer.invoke('delete-cron-job', jobId),
    getProviderUsage: (days: number) => ipcRenderer.invoke('get-provider-usage', days),

    // Tray popover window controls — no-ops from the full dashboard window.
    openDashboard: () => ipcRenderer.invoke('open-dashboard'),
    quitApp: () => ipcRenderer.invoke('quit-app'),
    closeTrayPopover: () => ipcRenderer.invoke('close-tray-popover'),
    resizeTrayWindow: (height: number) => ipcRenderer.send('tray-resize', height),
});

export {};
