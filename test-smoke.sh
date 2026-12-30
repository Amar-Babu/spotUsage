#!/bin/bash
# End-to-end smoke test: builds both binaries, boots a backend instance
# against a scratch database on non-default ports, and exercises the real
# CLI -> API -> SQLite path for the commands a user actually runs day to
# day. Not unit tests (those live alongside the Go source) — this is the
# "does the whole thing actually work when wired together" check, matching
# queue items #24/#33.
set -e

echo "=== SpotUsage Smoke Test ==="

GREEN='\033[0;32m'
RED='\033[0;31m'
NC='\033[0m'

FAIL=0
PASS=0

# `timeout` is a GNU coreutils command — not present on macOS by default
# (confirmed the hard way earlier in the same session that produced this
# script). Fall back to a portable background+kill wrapper when neither
# `timeout` nor Homebrew's `gtimeout` is available, so this script works
# on a stock macOS install, not just Linux CI.
run_with_timeout() {
    local secs="$1"; shift
    if command -v timeout >/dev/null 2>&1; then
        timeout "$secs" "$@"
        return $?
    elif command -v gtimeout >/dev/null 2>&1; then
        gtimeout "$secs" "$@"
        return $?
    fi
    "$@" &
    local pid=$!
    ( sleep "$secs" && kill "$pid" 2>/dev/null ) &
    local watchdog=$!
    wait "$pid" 2>/dev/null
    local status=$?
    kill "$watchdog" 2>/dev/null
    return $status
}

# Deliberately NOT 8000/8080 (the real defaults): a developer running this
# script while their own daily-use SpotUsage instance is already running
# would otherwise either fail to bind those ports, or — worse — have the
# CLI calls below silently default to hitting that real instance and
# mutate its actual config (session threshold, model mappings). Isolated
# ports make this script safe to run alongside a live instance.
SMOKE_API_PORT=18000
SMOKE_GATEWAY_PORT=18080
API_URL="http://localhost:${SMOKE_API_PORT}"
SPOTUSAGE="./bin/spotusage --api-url ${API_URL}"

test_case() {
    local name="$1"
    local cmd="$2"
    local expected="$3"

    echo -n "Testing: $name... "
    if output=$(eval "$cmd" 2>&1); then
        if [[ -z "$expected" ]] || [[ "$output" == *"$expected"* ]]; then
            echo -e "${GREEN}✓${NC}"
            PASS=$((PASS + 1))
        else
            echo -e "${RED}✗${NC}"
            echo "  Expected substring: $expected"
            echo "  Got: $output"
            FAIL=$((FAIL + 1))
        fi
    else
        echo -e "${RED}✗${NC}"
        echo "  Command failed: $output"
        FAIL=$((FAIL + 1))
    fi
}

echo "Building binaries..."
mkdir -p bin
CGO_ENABLED=1 go build -o bin/spotusage-backend ./backend
CGO_ENABLED=1 go build -o bin/spotusage ./cli
echo "Build complete."
echo ""

TEST_DB="$(mktemp -t spotusage-smoke-XXXXXX).db"
rm -f "$TEST_DB"

echo "Starting backend daemon on isolated ports ($SMOKE_API_PORT/$SMOKE_GATEWAY_PORT)..."
./bin/spotusage-backend -db "$TEST_DB" -api-port "$SMOKE_API_PORT" -gateway-port "$SMOKE_GATEWAY_PORT" &
BACKEND_PID=$!
echo "Backend PID: $BACKEND_PID"

cleanup() {
    echo ""
    echo "Cleaning up..."
    if kill -0 $BACKEND_PID 2>/dev/null; then
        kill $BACKEND_PID || true
        wait $BACKEND_PID 2>/dev/null || true
    fi
    rm -f "$TEST_DB"
}
trap cleanup EXIT

# Poll for the backend to actually be up rather than a fixed sleep — the
# original draft slept a flat 2s regardless of how fast (or slow) startup
# actually was.
echo -n "Waiting for backend to be ready..."
for i in $(seq 1 20); do
    if curl -s -o /dev/null "$API_URL/api/health"; then
        echo " ready"
        break
    fi
    if [ "$i" -eq 20 ]; then
        echo " FAILED — backend never came up"
        exit 1
    fi
    sleep 0.5
done

test_case "Status command" "$SPOTUSAGE status" "Session"
test_case "Config get" "$SPOTUSAGE config get" "Session threshold"
test_case "Config set threshold" "$SPOTUSAGE config set --session-threshold 80" ""
test_case "Models list (empty)" "$SPOTUSAGE models list" ""
test_case "Models add" "$SPOTUSAGE models add claude-3-opus-20250219 claude-3-5-sonnet-20241022" ""
test_case "Models list after add" "$SPOTUSAGE models list" "claude-3-opus"
test_case "Models remove" "$SPOTUSAGE models remove claude-3-opus-20250219" ""
test_case "Doctor (backend reachable)" "$SPOTUSAGE doctor" "Backend reachable"
test_case "Auth token mint" "$SPOTUSAGE auth token" "ID:"

echo -n "Testing: Watch command starts and exits cleanly... "
set +e  # a killed/timed-out watch process would otherwise trip `set -e` below
run_with_timeout 2 $SPOTUSAGE watch >/dev/null 2>&1
watch_exit=$?
set -e
# 0 = watch exited on its own; 124 = the `timeout`/`gtimeout` path's normal
# "killed after 2s" code; 137 = SIGKILL, what the portable fallback path
# produces instead — all three mean "still running as expected," not a failure.
if [ "$watch_exit" -eq 0 ] || [ "$watch_exit" -eq 124 ] || [ "$watch_exit" -eq 137 ]; then
    echo -e "${GREEN}✓${NC}"
    PASS=$((PASS + 1))
else
    echo -e "${RED}✗${NC}"
    FAIL=$((FAIL + 1))
fi

echo ""
echo "=== Test Summary ==="
echo -e "Passed: ${GREEN}$PASS${NC}"
echo -e "Failed: ${RED}$FAIL${NC}"

if [ $FAIL -gt 0 ]; then
    exit 1
fi

echo ""
echo -e "${GREEN}All smoke tests passed!${NC}"
exit 0
