import React, { useState, useEffect } from 'react';
import '../styles/settings.css';
import '../styles/controls.css';

const PROVIDER_TYPES = ['anthropic', 'openai', 'google'];

const Providers: React.FC = () => {
    const [config, setConfig] = useState<any>(null);
    const [usage, setUsage] = useState<any[]>([]);
    const [usageDays, setUsageDays] = useState(7);
    const [message, setMessage] = useState('');

    const [newProvider, setNewProvider] = useState({
        id: '',
        type: 'openai',
        apiKeyEnv: '',
        baseUrl: '',
        inputPrice: '',
        outputPrice: '',
    });
    const [newRoute, setNewRoute] = useState({
        exposed: '',
        provider: '',
        model: '',
        fallback: '',
    });

    const loadConfig = async () => {
        try {
            const result = await (window as any).api.getConfig();
            setConfig(result);
        } catch (err) {
            console.error('Failed to load config:', err);
        }
    };

    const loadUsage = async (days: number) => {
        try {
            const result = await (window as any).api.getProviderUsage(days);
            setUsage(result || []);
        } catch (err) {
            console.error('Failed to load provider usage:', err);
        }
    };

    useEffect(() => {
        loadConfig();
        loadUsage(usageDays);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    const handleAddProvider = async () => {
        if (!newProvider.id || !newProvider.type) {
            setMessage('❌ Provider ID and type are required');
            return;
        }
        try {
            const providers = { ...(config.providers || {}) };
            const pricing =
                newProvider.inputPrice || newProvider.outputPrice
                    ? {
                          input_per_million_usd: parseFloat(newProvider.inputPrice || '0'),
                          output_per_million_usd: parseFloat(newProvider.outputPrice || '0'),
                      }
                    : undefined;
            providers[newProvider.id] = {
                type: newProvider.type,
                base_url: newProvider.baseUrl || undefined,
                api_key_env: newProvider.apiKeyEnv || undefined,
                pricing,
            };
            await (window as any).api.updateConfig({ providers });
            setConfig({ ...config, providers });
            setNewProvider({
                id: '',
                type: 'openai',
                apiKeyEnv: '',
                baseUrl: '',
                inputPrice: '',
                outputPrice: '',
            });
            setMessage('✅ Provider added');
        } catch (err: any) {
            setMessage('❌ Failed to add provider: ' + err.message);
        }
    };

    const handleRemoveProvider = async (id: string) => {
        try {
            const providers = { ...(config.providers || {}) };
            delete providers[id];
            await (window as any).api.updateConfig({ providers });
            setConfig({ ...config, providers });
            setMessage('✅ Provider removed');
        } catch (err: any) {
            setMessage('❌ Failed to remove provider: ' + err.message);
        }
    };

    const handleAddRoute = async () => {
        if (!newRoute.exposed || !newRoute.provider || !newRoute.model) {
            setMessage('❌ Exposed model, provider, and target model are required');
            return;
        }
        try {
            const modelRoutes = { ...(config.model_routes || {}) };
            modelRoutes[newRoute.exposed] = {
                provider: newRoute.provider,
                model: newRoute.model,
                fallback_provider: newRoute.fallback || undefined,
            };
            await (window as any).api.updateConfig({ model_routes: modelRoutes });
            setConfig({ ...config, model_routes: modelRoutes });
            setNewRoute({ exposed: '', provider: '', model: '', fallback: '' });
            setMessage('✅ Route added');
        } catch (err: any) {
            setMessage('❌ Failed to add route: ' + err.message);
        }
    };

    const handleRemoveRoute = async (exposed: string) => {
        try {
            const modelRoutes = { ...(config.model_routes || {}) };
            delete modelRoutes[exposed];
            await (window as any).api.updateConfig({ model_routes: modelRoutes });
            setConfig({ ...config, model_routes: modelRoutes });
            setMessage('✅ Route removed');
        } catch (err: any) {
            setMessage('❌ Failed to remove route: ' + err.message);
        }
    };

    const handleUsageDaysChange = (days: number) => {
        setUsageDays(days);
        loadUsage(days);
    };

    if (!config) {
        return <div className="empty-state">Loading…</div>;
    }

    const providerIds = ['anthropic', ...Object.keys(config.providers || {})];
    const totalCost = usage.reduce((sum, row) => sum + (row.cost_usd || 0), 0);

    return (
        <>
            <div className="page-section">
                <div className="card">
                    <h2>Providers</h2>
                    <p className="card-desc">
                        Additional LLM providers the gateway can route to, alongside the
                        always-available default "anthropic" provider. Requests are only forwarded
                        to a provider when a model route below points at it.
                    </p>

                    <div className="models-list">
                        <div className="model-item">
                            <div className="model-info">
                                <span className="label">anthropic</span>
                                <span className="value">default, always available</span>
                            </div>
                        </div>
                        {Object.entries(config.providers || {}).map(([id, pc]: [string, any]) => (
                            <div key={id} className="model-item">
                                <div className="model-info">
                                    <span className="label">{id}</span>
                                    <span className="arrow">→</span>
                                    <span className="value">
                                        type={pc.type}
                                        {pc.api_key_env ? `, key env=${pc.api_key_env}` : ''}
                                        {pc.base_url ? `, base=${pc.base_url}` : ''}
                                        {pc.pricing
                                            ? `, $${pc.pricing.input_per_million_usd}/$${pc.pricing.output_per_million_usd} per M in/out`
                                            : ''}
                                    </span>
                                </div>
                                <button
                                    className="btn btn-sm btn-danger"
                                    onClick={() => handleRemoveProvider(id)}
                                >
                                    Remove
                                </button>
                            </div>
                        ))}
                    </div>

                    <div className="add-model">
                        <h3>Add provider</h3>
                        <div className="form-group">
                            <input
                                type="text"
                                placeholder="Provider ID (e.g., openai-prod)"
                                value={newProvider.id}
                                onChange={(e) =>
                                    setNewProvider({ ...newProvider, id: e.target.value })
                                }
                            />
                            <select
                                value={newProvider.type}
                                onChange={(e) =>
                                    setNewProvider({ ...newProvider, type: e.target.value })
                                }
                            >
                                {PROVIDER_TYPES.map((t) => (
                                    <option key={t} value={t}>
                                        {t}
                                    </option>
                                ))}
                            </select>
                            <input
                                type="text"
                                placeholder="API key env var (e.g., OPENAI_API_KEY)"
                                value={newProvider.apiKeyEnv}
                                onChange={(e) =>
                                    setNewProvider({ ...newProvider, apiKeyEnv: e.target.value })
                                }
                            />
                            <input
                                type="text"
                                placeholder="Base URL override (optional)"
                                value={newProvider.baseUrl}
                                onChange={(e) =>
                                    setNewProvider({ ...newProvider, baseUrl: e.target.value })
                                }
                            />
                            <input
                                type="number"
                                placeholder="$/M input tokens (optional)"
                                value={newProvider.inputPrice}
                                onChange={(e) =>
                                    setNewProvider({ ...newProvider, inputPrice: e.target.value })
                                }
                            />
                            <input
                                type="number"
                                placeholder="$/M output tokens (optional)"
                                value={newProvider.outputPrice}
                                onChange={(e) =>
                                    setNewProvider({ ...newProvider, outputPrice: e.target.value })
                                }
                            />
                            <button className="btn btn-primary" onClick={handleAddProvider}>
                                Add provider
                            </button>
                        </div>
                    </div>
                </div>
            </div>

            <div className="page-section">
                <div className="card">
                    <h2>Routing rules</h2>
                    <p className="card-desc">
                        Route an exposed model name to a specific provider + target model. Without a
                        route, a model falls back to the legacy model-mapping table (Settings), or
                        is proxied straight to Anthropic unchanged.
                    </p>

                    <div className="models-list">
                        {Object.entries(config.model_routes || {}).map(
                            ([exposed, route]: [string, any]) => (
                                <div key={exposed} className="model-item">
                                    <div className="model-info">
                                        <span className="label">{exposed}</span>
                                        <span className="arrow">→</span>
                                        <span className="value">
                                            {route.provider}:{route.model}
                                            {route.fallback_provider
                                                ? ` (fallback: ${route.fallback_provider})`
                                                : ''}
                                        </span>
                                    </div>
                                    <button
                                        className="btn btn-sm btn-danger"
                                        onClick={() => handleRemoveRoute(exposed)}
                                    >
                                        Remove
                                    </button>
                                </div>
                            )
                        )}
                        {(!config.model_routes ||
                            Object.keys(config.model_routes).length === 0) && (
                            <div className="empty-state">No routes configured yet</div>
                        )}
                    </div>

                    <div className="add-model">
                        <h3>Add route</h3>
                        <div className="form-group">
                            <input
                                type="text"
                                placeholder="Exposed model name"
                                value={newRoute.exposed}
                                onChange={(e) =>
                                    setNewRoute({ ...newRoute, exposed: e.target.value })
                                }
                            />
                            <select
                                value={newRoute.provider}
                                onChange={(e) =>
                                    setNewRoute({ ...newRoute, provider: e.target.value })
                                }
                            >
                                <option value="">Select provider…</option>
                                {providerIds.map((id) => (
                                    <option key={id} value={id}>
                                        {id}
                                    </option>
                                ))}
                            </select>
                            <input
                                type="text"
                                placeholder="Target model on that provider"
                                value={newRoute.model}
                                onChange={(e) =>
                                    setNewRoute({ ...newRoute, model: e.target.value })
                                }
                            />
                            <select
                                value={newRoute.fallback}
                                onChange={(e) =>
                                    setNewRoute({ ...newRoute, fallback: e.target.value })
                                }
                            >
                                <option value="">No fallback</option>
                                {providerIds
                                    .filter((id) => id !== newRoute.provider)
                                    .map((id) => (
                                        <option key={id} value={id}>
                                            {id}
                                        </option>
                                    ))}
                            </select>
                            <button className="btn btn-primary" onClick={handleAddRoute}>
                                Add route
                            </button>
                        </div>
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

            <div className="page-section">
                <div className="card">
                    <div className="card-header-row">
                        <h2>Cost breakdown</h2>
                        <select
                            value={usageDays}
                            onChange={(e) => handleUsageDaysChange(parseInt(e.target.value, 10))}
                        >
                            <option value={1}>Last 1 day</option>
                            <option value={7}>Last 7 days</option>
                            <option value={30}>Last 30 days</option>
                        </select>
                    </div>
                    <p className="card-desc">
                        Only non-streaming requests whose provider reported usage in a recognized
                        shape are counted here — a lower bound, not a complete accounting.
                    </p>

                    {usage.length === 0 ? (
                        <div className="empty-state">No provider usage recorded in this window</div>
                    ) : (
                        <table className="usage-table">
                            <thead>
                                <tr>
                                    <th>Provider</th>
                                    <th>Model</th>
                                    <th>Requests</th>
                                    <th>Input tokens</th>
                                    <th>Output tokens</th>
                                    <th>Cost (USD)</th>
                                </tr>
                            </thead>
                            <tbody>
                                {usage.map((row: any) => (
                                    <tr key={`${row.provider_id}:${row.model}`}>
                                        <td>{row.provider_id}</td>
                                        <td>{row.model}</td>
                                        <td>{row.request_count}</td>
                                        <td>{row.input_tokens.toLocaleString()}</td>
                                        <td>{row.output_tokens.toLocaleString()}</td>
                                        <td>${row.cost_usd.toFixed(4)}</td>
                                    </tr>
                                ))}
                            </tbody>
                            <tfoot>
                                <tr>
                                    <td colSpan={5}>
                                        <strong>Total</strong>
                                    </td>
                                    <td>
                                        <strong>${totalCost.toFixed(4)}</strong>
                                    </td>
                                </tr>
                            </tfoot>
                        </table>
                    )}
                </div>
            </div>
        </>
    );
};

export default Providers;
