import React, { useState } from 'react';
import '../styles/jobs.css';

interface JobsProps {
    jobs: any[];
    onReorder?: (jobId: string, direction: 'up' | 'down') => void;
    onDelete?: (jobId: string) => void;
    onClearAll?: () => void;
}

const STATUS_BADGE: Record<string, string> = {
    running: 'badge-info',
    sleeping: 'badge-neutral',
    queued: 'badge-neutral',
    waiting_permission: 'badge-warning',
    waiting_input: 'badge-warning',
    completed: 'badge-success',
    error: 'badge-danger',
    done: 'badge-success',
};

const STATUS_LABEL: Record<string, string> = {
    running: 'Running',
    sleeping: 'Sleeping',
    queued: 'Queued',
    waiting_permission: 'Needs permission',
    waiting_input: 'Needs input',
    completed: 'Completed',
    error: 'Error',
    done: 'Done',
};

const TaskRow: React.FC<{ task: any }> = ({ task }) => (
    <div className="task-row">
        <span className="task-seq">{task.sequence_number}</span>
        <span className="task-title">{task.title}</span>
        <span className={`badge ${STATUS_BADGE[task.status] || 'badge-neutral'}`}>
            {STATUS_LABEL[task.status] || task.status}
        </span>
    </div>
);

const JobCard: React.FC<{
    job: any;
    onReorder?: (jobId: string, direction: 'up' | 'down') => void;
    onDelete?: (jobId: string) => void;
    canMoveUp?: boolean;
    canMoveDown?: boolean;
}> = ({ job, onReorder, onDelete, canMoveUp, canMoveDown }) => {
    const [expanded, setExpanded] = useState(false);
    const [tasks, setTasks] = useState<any[] | null>(null);
    const [loading, setLoading] = useState(false);

    const fetchTasks = async () => {
        setLoading(true);
        try {
            const result = await (window as any).api.getCronTasks(job.id);
            setTasks(result || []);
        } catch {
            setTasks([]);
        } finally {
            setLoading(false);
        }
    };

    const toggle = async () => {
        const next = !expanded;
        setExpanded(next);
        if (next) {
            // Always refetch on expand rather than caching the first
            // fetch forever — a job's task list changes constantly
            // (statuses flip, tasks complete) and this component instance
            // can stay mounted across backend restarts/deploys, so a
            // one-time-only fetch can go stale and never recover without
            // reloading the whole app. The cost is one extra request per
            // expand, not per poll tick.
            await fetchTasks();
        }
    };

    const refresh = async (e: React.MouseEvent) => {
        e.stopPropagation();
        await fetchTasks();
    };

    const progress =
        job.total_tasks > 0 ? Math.round((job.completed_tasks / job.total_tasks) * 100) : 0;

    return (
        <div className="card job-card">
            <div className="job-card-header" onClick={toggle}>
                <div className="job-card-main">
                    <div className="job-card-title-row">
                        <span className="job-expand">{expanded ? '▾' : '▸'}</span>
                        <span className="job-title">{job.description}</span>
                        <span className={`badge ${STATUS_BADGE[job.status] || 'badge-neutral'}`}>
                            {STATUS_LABEL[job.status] || job.status}
                        </span>
                        {onReorder && (
                            <div className="job-reorder" onClick={(e) => e.stopPropagation()}>
                                <button
                                    className="btn-icon"
                                    title="Move up in queue"
                                    disabled={!canMoveUp}
                                    onClick={() => onReorder(job.id, 'up')}
                                >
                                    ▲
                                </button>
                                <button
                                    className="btn-icon"
                                    title="Move down in queue"
                                    disabled={!canMoveDown}
                                    onClick={() => onReorder(job.id, 'down')}
                                >
                                    ▼
                                </button>
                            </div>
                        )}
                        {onDelete && (
                            <button
                                className="btn-icon"
                                title="Remove job"
                                onClick={(e) => {
                                    e.stopPropagation();
                                    onDelete(job.id);
                                }}
                            >
                                ✕
                            </button>
                        )}
                    </div>
                    {job.total_tasks > 0 && (
                        <div className="job-progress-row">
                            <div className="usage-bar">
                                <div
                                    className="usage-bar-fill"
                                    style={{ width: `${progress}%`, background: 'var(--accent)' }}
                                />
                            </div>
                            <span className="job-progress-label">
                                {job.completed_tasks}/{job.total_tasks} tasks
                            </span>
                        </div>
                    )}
                </div>
            </div>

            {expanded && (
                <div className="job-tasks">
                    <div className="job-tasks-toolbar">
                        <button
                            className="btn-icon"
                            title="Refresh tasks"
                            onClick={refresh}
                            disabled={loading}
                        >
                            ⟳
                        </button>
                    </div>
                    {loading && <div className="empty-state">Loading tasks…</div>}
                    {!loading && tasks && tasks.length === 0 && (
                        <div className="empty-state">No tasks registered yet for this job.</div>
                    )}
                    {!loading && tasks && tasks.map((t: any) => <TaskRow key={t.id} task={t} />)}
                </div>
            )}
        </div>
    );
};

const Jobs: React.FC<JobsProps> = ({ jobs, onReorder, onDelete, onClearAll }) => {
    // `jobs` already arrives in queue order (priority ascending — see
    // ListCronJobs, backend/db/cron.go), so array position IS queue
    // position; no separate sort needed here.
    const active = jobs.filter((j) =>
        ['running', 'sleeping', 'queued', 'waiting_permission', 'waiting_input'].includes(j.status)
    );
    const history = jobs.filter((j) => ['completed', 'error'].includes(j.status));

    return (
        <>
            <div className="page-section">
                <div className="section-title-row">
                    <div className="section-title">Active ({active.length}/5)</div>
                    {onClearAll && jobs.length > 0 && (
                        <button className="btn-secondary" onClick={onClearAll}>
                            Clear all
                        </button>
                    )}
                </div>
                {active.length === 0 && (
                    <div className="card">
                        <div className="empty-state">
                            No autonomous tasks running right now.
                            <div style={{ marginTop: 10 }}>
                                Start one from Claude Code with{' '}
                                <code>/cron &lt;description&gt;</code> — it will break the work into
                                tasks, pause automatically at your usage threshold, and resume on
                                its own once quota resets. Up to 5 jobs can be queued at once —
                                reorder them with the ▲/▼ buttons.
                            </div>
                        </div>
                    </div>
                )}
                {active.map((job, i) => (
                    <JobCard
                        key={job.id}
                        job={job}
                        onReorder={onReorder}
                        onDelete={onDelete}
                        canMoveUp={i > 0}
                        canMoveDown={i < active.length - 1}
                    />
                ))}
            </div>

            {history.length > 0 && (
                <div className="page-section">
                    <div className="section-title">History ({history.length})</div>
                    {history.map((job) => (
                        <JobCard key={job.id} job={job} onDelete={onDelete} />
                    ))}
                </div>
            )}
        </>
    );
};

export default Jobs;
