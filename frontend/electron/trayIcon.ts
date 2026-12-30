import { BrowserWindow, nativeImage, NativeImage } from 'electron';

// Renders the menu bar icon as a live dual-ring gauge with the two exact
// percentages stacked vertically beside it — outer ring/top number = session
// (5h), inner ring/bottom number = weekly (7d). Each fills toward its own
// threshold and shifts green → amber → red, the same semantics as every
// other usage indicator in the app.
//
// NSStatusItem titles (Tray.setTitle on macOS) are a single line — there is
// no way to stack two numbers vertically using the native title API. So
// both the rings and the two-line text are baked into one wide bitmap
// instead, the same technique native menu bar meters (battery %, iStat
// Menus) use for anything richer than plain text.
//
// There is no way to draw arbitrary vector graphics into a NativeImage
// directly, and no canvas/sharp dependency in this project (minimal-deps
// ethos — see backend/db/cron.go's ID-generation comment for the same
// principle applied elsewhere). So this renders real HTML/SVG in a
// BrowserWindow created with webPreferences.offscreen — Electron's actual
// headless-rendering mode, which paints into a memory buffer and is never
// presented on any display — and reads the bitmap back via the 'paint'
// event on every refresh.

let gaugeWindow: BrowserWindow | null = null;
let ready: Promise<void> | null = null;

// Render canvas — wide enough for rings + two stacked text lines, then
// downscaled to the actual tray height for crisp @1x/@2x reps.
const SIZE_W = 620;
const SIZE_H = 256;
const TRAY_H1X = 22;
const TRAY_W1X = Math.round((SIZE_W / SIZE_H) * TRAY_H1X); // ~53
const TRAY_H2X = TRAY_H1X * 2;
const TRAY_W2X = TRAY_W1X * 2;

function gaugeHtml(): string {
    return `<!DOCTYPE html><html><head><style>
        html,body{margin:0;padding:0;background:transparent;overflow:hidden;}
        svg{display:block;}
        text{font-family:-apple-system,BlinkMacSystemFont,'SF Pro Display',sans-serif;font-weight:700;}
    </style></head><body>
    <svg id="svg" width="${SIZE_W}" height="${SIZE_H}" viewBox="0 0 ${SIZE_W} ${SIZE_H}" xmlns="http://www.w3.org/2000/svg">
        <circle id="outerTrack" cx="128" cy="128" r="108" fill="none" stroke="rgba(128,128,128,0.38)" stroke-width="26"/>
        <circle id="outerFill" cx="128" cy="128" r="108" fill="none" stroke-width="26" stroke-linecap="round"
            transform="rotate(-90 128 128)"/>
        <circle id="innerTrack" cx="128" cy="128" r="66" fill="none" stroke="rgba(128,128,128,0.38)" stroke-width="26"/>
        <circle id="innerFill" cx="128" cy="128" r="66" fill="none" stroke-width="26" stroke-linecap="round"
            transform="rotate(-90 128 128)"/>
        <text id="sessionText" x="288" y="120" font-size="92" text-anchor="start" dominant-baseline="middle"></text>
        <text id="weeklyText" x="288" y="212" font-size="92" text-anchor="start" dominant-baseline="middle"></text>
    </svg>
    <script>
        const TAU_OUTER = 2 * Math.PI * 108;
        const TAU_INNER = 2 * Math.PI * 66;
        window.setRings = (sessionPercent, sessionColor, sessionLabel, weeklyPercent, weeklyColor, weeklyLabel) => {
            const s = Math.max(0, Math.min(sessionPercent, 100)) / 100;
            const w = Math.max(0, Math.min(weeklyPercent, 100)) / 100;
            const outer = document.getElementById('outerFill');
            const inner = document.getElementById('innerFill');
            outer.setAttribute('stroke', sessionColor);
            outer.setAttribute('stroke-dasharray', TAU_OUTER);
            outer.setAttribute('stroke-dashoffset', TAU_OUTER * (1 - s));
            inner.setAttribute('stroke', weeklyColor);
            inner.setAttribute('stroke-dasharray', TAU_INNER);
            inner.setAttribute('stroke-dashoffset', TAU_INNER * (1 - w));

            const sessionText = document.getElementById('sessionText');
            const weeklyText = document.getElementById('weeklyText');
            sessionText.textContent = sessionLabel;
            sessionText.setAttribute('fill', sessionColor);
            weeklyText.textContent = weeklyLabel;
            weeklyText.setAttribute('fill', weeklyColor);
        };
    </script>
    </body></html>`;
}

function ensureWindow(): Promise<void> {
    if (ready) return ready;

    gaugeWindow = new BrowserWindow({
        width: SIZE_W,
        height: SIZE_H,
        frame: false,
        transparent: true,
        backgroundColor: '#00000000',
        show: false,
        skipTaskbar: true,
        resizable: false,
        focusable: false,
        hasShadow: false,
        // Real headless rendering — draws into an off-DOM compositor buffer
        // and is never presented on any display. An earlier version of this
        // tried to fake "off-screen" with x:-3000,y:-3000 + showInactive(),
        // but macOS/Cocoa clamps windows whose frame doesn't intersect any
        // display back onto the primary screen when they're shown — that
        // surfaced as a huge ring+text overlay flashing over the user's
        // desktop. offscreen:true has no such failure mode: show()/
        // showInactive() are never called at all, so there's nothing for
        // the window manager to reposition.
        webPreferences: { offscreen: true },
    });

    ready = new Promise((resolve) => {
        gaugeWindow!.webContents.once('did-finish-load', () => resolve());
    });

    gaugeWindow.loadURL(`data:text/html,${encodeURIComponent(gaugeHtml())}`);
    return ready;
}

function ringColor(percent: number, threshold: number): string {
    if (percent < 0) return '#8e8e93';
    if (percent >= threshold) return '#ff3b30';
    if (percent >= threshold * 0.8) return '#ff9500';
    return '#34c759';
}

function pctLabel(percent: number): string {
    return percent < 0 ? '—' : `${Math.round(percent)}%`;
}

export async function renderGaugeIcon(
    sessionPercent: number,
    sessionThreshold: number,
    weeklyPercent: number,
    weeklyThreshold: number
): Promise<NativeImage> {
    await ensureWindow();
    const win = gaugeWindow!;

    const sessionColor = ringColor(sessionPercent, sessionThreshold);
    const weeklyColor = ringColor(weeklyPercent, weeklyThreshold);

    await win.webContents.executeJavaScript(
        `window.setRings(${sessionPercent}, ${JSON.stringify(sessionColor)}, ${JSON.stringify(pctLabel(sessionPercent))}, ` +
            `${weeklyPercent}, ${JSON.stringify(weeklyColor)}, ${JSON.stringify(pctLabel(weeklyPercent))})`
    );

    // Offscreen webContents don't paint continuously on their own — invalidate()
    // forces one frame, and the 'paint' event is the documented way to read it
    // back (capturePage() isn't guaranteed to reflect a fresh frame here).
    const capture = await new Promise<NativeImage>((resolve) => {
        win.webContents.once('paint', (_event, _dirty, image) => resolve(image));
        win.webContents.invalidate();
    });

    const rep1x = capture.resize({ width: TRAY_W1X, height: TRAY_H1X, quality: 'best' });
    const rep2x = capture.resize({ width: TRAY_W2X, height: TRAY_H2X, quality: 'best' });

    const combined = nativeImage.createEmpty();
    combined.addRepresentation({
        scaleFactor: 1,
        width: TRAY_W1X,
        height: TRAY_H1X,
        buffer: rep1x.toPNG(),
    });
    combined.addRepresentation({
        scaleFactor: 2,
        width: TRAY_W2X,
        height: TRAY_H2X,
        buffer: rep2x.toPNG(),
    });
    return combined;
}
