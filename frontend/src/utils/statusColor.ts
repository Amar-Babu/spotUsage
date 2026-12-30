// Helper to compute the "worst-of-both" usage indicator color
// Red: if session OR weekly usage percent >= its configured threshold
// Orange: if either >= 80% of its threshold (and neither is at/over)
// Green: if both are below 80% of their thresholds
// Gray: if usage data unavailable (both percents are negative sentinel)

export function getUsageIndicatorColor(
    sessionPercent: number,
    sessionThreshold: number,
    weeklyPercent: number,
    weeklyThreshold: number
): 'red' | 'orange' | 'green' | 'gray' {
    // Gray if both are unknown (sentinel value < 0)
    if (sessionPercent < 0 && weeklyPercent < 0) {
        return 'gray';
    }

    // Red if either axis is at/over its threshold
    if (
        (sessionPercent >= 0 && sessionPercent >= sessionThreshold) ||
        (weeklyPercent >= 0 && weeklyPercent >= weeklyThreshold)
    ) {
        return 'red';
    }

    // Orange if either axis is >= 80% of its threshold (and neither is at/over)
    if (
        (sessionPercent >= 0 && sessionPercent >= sessionThreshold * 0.8) ||
        (weeklyPercent >= 0 && weeklyPercent >= weeklyThreshold * 0.8)
    ) {
        return 'orange';
    }

    // Green if both are below 80% of their thresholds
    return 'green';
}
