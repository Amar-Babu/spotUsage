import React, { useEffect, useState } from 'react';

interface ConnectProps {
    status: any;
}

const CopyBlock: React.FC<{ code: string }> = ({ code }) => {
    const [copied, setCopied] = useState(false);

    const copy = async () => {
        await navigator.clipboard.writeText(code);
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
    };

    return (
        <div className="code-block">
            {code}
            <button className={`copy-btn ${copied ? 'copied' : ''}`} onClick={copy}>
                {copied ? 'Copied' : 'Copy'}
            </button>
        </div>
    );
};

const Connect: React.FC<ConnectProps> = ({ status }) => {
    const [config, setConfig] = useState<any>(null);
    const [reachable, setReachable] = useState<'checking' | 'ok' | 'fail'>('checking');

    useEffect(() => {
        (window as any).api
            .getConfig()
            .then(setConfig)
            .catch(() => {});
    }, []);

    const gatewayPort = config?.gateway_port || 8080;
    const gatewayUrl = `http://localhost:${gatewayPort}`;

    useEffect(() => {
        const check = async () => {
            try {
                const res = await fetch(`${gatewayUrl}/health`);
                setReachable(res.ok ? 'ok' : 'fail');
            } catch {
                setReachable('fail');
            }
        };
        check();
        const interval = setInterval(check, 8000);
        return () => clearInterval(interval);
    }, [gatewayUrl]);

    const configSnippet = `{\n  "api_base_url": "${gatewayUrl}"\n}`;

    return (
        <>
            <div className="page-section">
                <div className="card">
                    <div
                        style={{
                            display: 'flex',
                            justifyContent: 'space-between',
                            alignItems: 'flex-start',
                        }}
                    >
                        <div>
                            <h2>Gateway status</h2>
                            <p className="card-desc" style={{ marginBottom: 0 }}>
                                {gatewayUrl} — every request an agent makes flows through here on
                                its way to Claude.
                            </p>
                        </div>
                        <span
                            className={`badge ${reachable === 'ok' ? 'badge-success' : reachable === 'checking' ? 'badge-neutral' : 'badge-danger'}`}
                        >
                            {reachable === 'ok'
                                ? 'Reachable'
                                : reachable === 'checking'
                                  ? 'Checking…'
                                  : 'Unreachable'}
                        </span>
                    </div>
                </div>
            </div>

            <div className="page-section">
                <div className="section-title">Step 1 — Point Claude Code at the gateway</div>
                <div className="card">
                    <h3>Environment variable (recommended)</h3>
                    <p className="card-desc">
                        Run once in your shell, or add to ~/.zshrc / ~/.bash_profile:
                    </p>
                    <CopyBlock code={`export ANTHROPIC_API_BASE_URL="${gatewayUrl}"`} />
                </div>
            </div>

            <div className="page-section">
                <div className="section-title">Step 2 — Alternative connection methods</div>
                <div className="card">
                    <h3>Claude config file</h3>
                    <p className="card-desc">~/.claude/config.json</p>
                    <CopyBlock code={configSnippet} />
                </div>
                <div className="card">
                    <h3>One-off CLI flag</h3>
                    <p className="card-desc">
                        For a single invocation without changing your environment:
                    </p>
                    <CopyBlock code={`claude --api-base ${gatewayUrl} "your prompt here"`} />
                </div>
                <div className="card">
                    <h3>Any other agent or SDK</h3>
                    <p className="card-desc">
                        Anything that speaks the Anthropic Messages API can be pointed here — set
                        its base URL / endpoint override to <code>{gatewayUrl}</code> instead of{' '}
                        <code>api.anthropic.com</code>. Requests are proxied through transparently
                        and counted toward your usage.
                    </p>
                </div>
            </div>

            <div className="page-section">
                <div className="section-title">Step 3 — Verify it's working</div>
                <div className="card">
                    <h3>Send a test prompt</h3>
                    <CopyBlock code={`claude "Say hello"`} />
                    <p className="help-text">
                        Watch the Overview tab —{' '}
                        {status
                            ? `currently at ${Math.round(status.session_usage_percent)}%`
                            : 'usage'}{' '}
                        session usage should tick up once the response comes back. If it doesn't
                        move, the agent is still calling Anthropic directly instead of the gateway.
                    </p>
                </div>
            </div>
        </>
    );
};

export default Connect;
