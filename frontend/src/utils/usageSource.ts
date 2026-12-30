// Helpers for interpreting GatewayStatus.usage_source.
//
// The backend resolves usage from three sources, in descending freshness
// (see resolveUsage, backend/main.go):
//
//   'statusline' — rate_limits handed to Claude Code's own statusline on every
//                  render. Authoritative, local file read, never rate-limited.
//   'live'       — the undocumented OAuth usage endpoint. Equally
//                  authoritative but throttled, so it can lag.
//   'estimated'  — local transcript token-sum approximation. A real fallback,
//                  and the only one worth warning the user about.
//
// These predicates exist because 'statusline' was added after the UI had
// already hardcoded `=== 'live'` in four places; each of those would have
// silently relabelled the *best* source as "Estimated".

export type UsageSource = 'statusline' | 'live' | 'estimated' | string | undefined;

/** True when the numbers came from Anthropic rather than a local guess. */
export function isAuthoritative(source: UsageSource): boolean {
    return source === 'statusline' || source === 'live';
}

/** Short badge label, e.g. for the topbar. */
export function usageSourceLabel(source: UsageSource): string {
    return isAuthoritative(source) ? 'Live data' : 'Estimated';
}

/** Longer label naming the actual path, for the dashboard and tooltips. */
export function usageSourceDetail(source: UsageSource): string {
    switch (source) {
        case 'statusline':
            return 'Live (via Claude Code statusline)';
        case 'live':
            return 'Live (Anthropic reported)';
        default:
            return 'Estimated (local)';
    }
}
