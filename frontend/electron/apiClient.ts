// Thin fetch-based client for the SpotUsage backend REST API, used by the
// Electron main process. Mirrors cli/internal/apiclient's Go client in
// spirit (same Get/Post shape, same "backend down" hint), but this is a
// separate implementation — there's no way to share code between a Go
// binary and an Electron/Node process.
//
// Design decision: the main process does NOT spawn/manage the backend
// daemon itself. It assumes the backend is already running (via
// `spotusage daemon start` or `make start`), same assumption the CLI
// makes. Duplicating PID-file lifecycle management in two languages isn't
// worth it — see frontend/TODO.md Phase 2.

const API_BASE = 'http://localhost:8000';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
    let res: Response;
    try {
        res = await fetch(`${API_BASE}${path}`, init);
    } catch (err) {
        throw new Error(
            `Could not reach SpotUsage backend at ${API_BASE} ` +
                `(is it running? try 'spotusage daemon start'): ${(err as Error).message}`
        );
    }

    const text = await res.text();
    if (!res.ok) {
        throw new Error(
            `${init?.method ?? 'GET'} ${path}: ${res.status} ${res.statusText} (${text})`
        );
    }
    return text ? (JSON.parse(text) as T) : (undefined as T);
}

export function getConfig(): Promise<any> {
    return request('/api/config');
}

export function updateConfig(body: any): Promise<any> {
    return request('/api/config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
    });
}

export function getStatus(): Promise<any> {
    return request('/api/status');
}

export function getUsage(): Promise<any> {
    return request('/api/usage');
}

export function forceUsageRefresh(): Promise<any> {
    return request('/api/usage/refresh', { method: 'POST' });
}

export function startGateway(): Promise<any> {
    return request('/api/gateway/start', { method: 'POST' });
}

export function stopGateway(): Promise<any> {
    return request('/api/gateway/stop', { method: 'POST' });
}

export function getCronJobs(): Promise<any> {
    return request('/api/cron/jobs');
}

export function getCronTasks(jobId: string): Promise<any> {
    return request(`/api/cron/jobs/${jobId}/tasks`);
}

export function reorderCronJob(jobId: string, direction: 'up' | 'down'): Promise<any> {
    return request(`/api/cron/jobs/${jobId}/priority`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ direction }),
    });
}

export function deleteCronJob(jobId: string): Promise<any> {
    return request(`/api/cron/jobs/${jobId}`, { method: 'DELETE' });
}

export function getProviderUsage(days: number): Promise<any> {
    return request(`/api/usage/providers?days=${days}`);
}
