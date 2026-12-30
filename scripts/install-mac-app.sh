#!/bin/bash
# Installs SpotUsage's backend daemon and menu-bar app as macOS LaunchAgents,
# so both come back up automatically after a login/restart — without this,
# a reboot silently kills the tray icon and the gateway with it, defeating
# the whole point of a background usage monitor.
#
# Usage:
#   scripts/install-mac-app.sh            # build + install + start now
#   scripts/install-mac-app.sh --uninstall
#
# What this does NOT do (see EXECUTION_QUEUE.md item #33): produce a signed,
# notarized .app via electron-builder. It runs Electron directly against the
# built `frontend/build/` assets — functionally the same app, just not yet
# packaged as a distributable .dmg.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LAUNCH_AGENTS_DIR="$HOME/Library/LaunchAgents"
BACKEND_LABEL="com.spotusage.backend"
APP_LABEL="com.spotusage.app"
BACKEND_PLIST="$LAUNCH_AGENTS_DIR/$BACKEND_LABEL.plist"
APP_PLIST="$LAUNCH_AGENTS_DIR/$APP_LABEL.plist"
LOG_DIR="$HOME/.spotUsage"

uninstall() {
    echo "Stopping and removing SpotUsage LaunchAgents..."
    launchctl unload "$BACKEND_PLIST" 2>/dev/null || true
    launchctl unload "$APP_PLIST" 2>/dev/null || true
    rm -f "$BACKEND_PLIST" "$APP_PLIST"
    "$REPO_ROOT/bin/spotusage" daemon stop 2>/dev/null || true
    pkill -f "node_modules/electron/dist/Electron.app/Contents/MacOS/Electron $REPO_ROOT/frontend" 2>/dev/null || true
    echo "✅ Uninstalled. SpotUsage will no longer launch at login."
    exit 0
}

if [ "${1:-}" = "--uninstall" ]; then
    uninstall
fi

echo "== SpotUsage macOS install =="
echo "Repo: $REPO_ROOT"

echo ""
echo "-- Building backend + CLI --"
cd "$REPO_ROOT"
make build-backend >/dev/null
make build-cli >/dev/null
echo "✅ bin/spotUsage-backend, bin/spotusage built"

echo ""
echo "-- Building frontend (production assets, no dev server needed) --"
cd "$REPO_ROOT/frontend"
npm run build:main >/dev/null
npm run react-build >/dev/null
echo "✅ frontend/dist/, frontend/build/ built"

ELECTRON_BIN="$REPO_ROOT/frontend/node_modules/electron/dist/Electron.app/Contents/MacOS/Electron"
if [ ! -x "$ELECTRON_BIN" ]; then
    echo "❌ Electron binary not found at $ELECTRON_BIN — run 'npm install' in frontend/ first." >&2
    exit 1
fi

mkdir -p "$LAUNCH_AGENTS_DIR" "$LOG_DIR"

echo ""
echo "-- Writing LaunchAgents --"

# Backend: RunAtLoad only, no KeepAlive. `spotusage daemon start` is
# idempotent (no-ops if already running) and exits immediately once the
# backend is healthy — it's not a long-running foreground process, so
# KeepAlive would just make launchd re-invoke it pointlessly on a loop.
cat > "$BACKEND_PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>$BACKEND_LABEL</string>
    <key>ProgramArguments</key>
    <array>
        <string>$REPO_ROOT/bin/spotusage</string>
        <string>daemon</string>
        <string>start</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>StandardOutPath</key>
    <string>$LOG_DIR/launchagent-backend.log</string>
    <key>StandardErrorPath</key>
    <string>$LOG_DIR/launchagent-backend.log</string>
</dict>
</plist>
EOF

# App: RunAtLoad only, deliberately no KeepAlive — the popover has an
# explicit Quit button; KeepAlive would fight the user's own choice to
# close the app by immediately relaunching it.
cat > "$APP_PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>$APP_LABEL</string>
    <key>ProgramArguments</key>
    <array>
        <string>$ELECTRON_BIN</string>
        <string>$REPO_ROOT/frontend</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>ProcessType</key>
    <string>Interactive</string>
    <key>StandardOutPath</key>
    <string>$LOG_DIR/launchagent-app.log</string>
    <key>StandardErrorPath</key>
    <string>$LOG_DIR/launchagent-app.log</string>
</dict>
</plist>
EOF

echo "✅ $BACKEND_PLIST"
echo "✅ $APP_PLIST"

echo ""
echo "-- Loading (starts both now, and on every future login) --"
launchctl unload "$BACKEND_PLIST" 2>/dev/null || true
launchctl unload "$APP_PLIST" 2>/dev/null || true
launchctl load "$BACKEND_PLIST"
launchctl load "$APP_PLIST"

sleep 2
if "$REPO_ROOT/bin/spotusage" status >/dev/null 2>&1; then
    echo "✅ Backend is running"
else
    echo "⚠️  Backend didn't respond yet — check $LOG_DIR/launchagent-backend.log"
fi

echo ""
echo "== Done =="
echo "SpotUsage's backend and menu-bar app will now start automatically at login."
echo "Look for the usage indicator in your menu bar (e.g. 🟢 NN%)."
echo ""
echo "To undo: scripts/install-mac-app.sh --uninstall"
