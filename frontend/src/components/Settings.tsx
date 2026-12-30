import React, { useState, useEffect } from 'react';
import '../styles/settings.css';

const Settings: React.FC = () => {
    const [config, setConfig] = useState<any>(null);
    const [newModel, setNewModel] = useState({ exposed: '', claude: '' });
    const [refreshInterval, setRefreshInterval] = useState('');
    const [message, setMessage] = useState('');

    const loadConfig = async () => {
        try {
            const result = await (window as any).api.getConfig();
            setConfig(result);
            setRefreshInterval(String(result.refresh_interval_seconds || 600));
        } catch (err) {
            console.error('Failed to load config:', err);
        }
    };

    useEffect(() => {
        loadConfig();
    }, []);

    const handleAddModel = async () => {
        if (!newModel.exposed || !newModel.claude) {
            setMessage('❌ Please fill in both fields');
            return;
        }

        try {
            const updatedMappings = {
                ...(config.model_mappings || {}),
                [newModel.exposed]: newModel.claude,
            };
            await (window as any).api.updateConfig({ model_mappings: updatedMappings });
            setConfig({ ...config, model_mappings: updatedMappings });
            setNewModel({ exposed: '', claude: '' });
            setMessage('✅ Model added successfully');
        } catch (err: any) {
            setMessage('❌ Failed to add model: ' + err.message);
        }
    };

    const handleRemoveModel = async (exposed: string) => {
        try {
            const updatedMappings = { ...(config.model_mappings || {}) };
            delete updatedMappings[exposed];
            // Deliberately sent even when empty ({}), not omitted — the
            // backend distinguishes "field absent" (leave unchanged) from
            // "explicitly empty" (clear it). See cli/internal/apiclient's
            // ConfigUpdateRequest.ModelMappings doc comment for the same
            // rule enforced on the CLI side.
            await (window as any).api.updateConfig({ model_mappings: updatedMappings });
            setConfig({ ...config, model_mappings: updatedMappings });
            setMessage('✅ Model removed successfully');
        } catch (err: any) {
            setMessage('❌ Failed to remove model: ' + err.message);
        }
    };

    const handleSaveRefreshInterval = async () => {
        const seconds = parseInt(refreshInterval, 10);
        if (isNaN(seconds) || seconds <= 0) {
            setMessage('❌ Refresh interval must be a positive number');
            return;
        }

        try {
            await (window as any).api.updateConfig({ refresh_interval_seconds: seconds });
            setConfig({ ...config, refresh_interval_seconds: seconds });
            setMessage('✅ Refresh interval updated successfully');
        } catch (err: any) {
            setMessage('❌ Failed to update refresh interval: ' + err.message);
        }
    };

    if (!config) {
        return <div className="empty-state">Loading…</div>;
    }

    return (
        <>
            <div className="page-section">
                <div className="card">
                    <h2>Model mappings</h2>
                    <p className="card-desc">
                        Configure which models are exposed via the gateway and how they map to
                        Claude models.
                    </p>

                    <div className="models-list">
                        {Object.entries(config.model_mappings || {}).map(
                            ([exposed, claude]: [string, any]) => (
                                <div key={exposed} className="model-item">
                                    <div className="model-info">
                                        <span className="label">{exposed}</span>
                                        <span className="arrow">→</span>
                                        <span className="value">{claude}</span>
                                    </div>
                                    <button
                                        className="btn btn-sm btn-danger"
                                        onClick={() => handleRemoveModel(exposed)}
                                    >
                                        Remove
                                    </button>
                                </div>
                            )
                        )}
                        {(!config.model_mappings ||
                            Object.keys(config.model_mappings).length === 0) && (
                            <div className="empty-state">No models configured yet</div>
                        )}
                    </div>

                    <div className="add-model">
                        <h3>Add new model</h3>
                        <div className="form-group">
                            <input
                                type="text"
                                placeholder="Exposed model name (e.g., gpt-4-like)"
                                value={newModel.exposed}
                                onChange={(e) =>
                                    setNewModel({ ...newModel, exposed: e.target.value })
                                }
                            />
                            <input
                                type="text"
                                placeholder="Claude model ID (e.g., claude-3-5-sonnet-20241022)"
                                value={newModel.claude}
                                onChange={(e) =>
                                    setNewModel({ ...newModel, claude: e.target.value })
                                }
                            />
                            <button className="btn btn-primary" onClick={handleAddModel}>
                                Add model
                            </button>
                        </div>
                    </div>
                </div>
            </div>

            <div className="page-section">
                <div className="card">
                    <h2>API configuration</h2>
                    <div className="config-item">
                        <span className="label">Gateway port</span>
                        <span className="value">{config.gateway_port || 8080}</span>
                    </div>
                    <div className="config-item">
                        <span className="label">API port</span>
                        <span className="value">{config.api_port || 8000}</span>
                    </div>
                    <div className="config-item">
                        <span className="label">Notification frequency</span>
                        <span className="value">{config.notification_freq || 5}% increments</span>
                    </div>

                    <div className="form-group" style={{ marginTop: 14 }}>
                        <label htmlFor="refresh-interval">Refresh interval (seconds)</label>
                        <div className="input-with-button">
                            <input
                                id="refresh-interval"
                                type="number"
                                min="1"
                                value={refreshInterval}
                                onChange={(e) => setRefreshInterval(e.target.value)}
                                placeholder="600"
                            />
                            <button
                                className="btn btn-primary btn-sm"
                                onClick={handleSaveRefreshInterval}
                            >
                                Save
                            </button>
                        </div>
                        <p className="help-text">
                            How often the backend re-scans for usage updates. Lower values mean
                            fresher numbers but more frequent scans.
                        </p>
                    </div>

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

export default Settings;
