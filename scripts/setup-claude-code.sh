#!/bin/bash
set -e

# SpotUsage Claude Code Setup Script
# Automatically configures Claude Code to route through SpotUsage gateway

echo "🚀 SpotUsage Claude Code Setup"
echo "=============================="
echo ""

# Detect shell profile
if [[ -f ~/.zshrc ]]; then
    PROFILE=~/.zshrc
elif [[ -f ~/.bash_profile ]]; then
    PROFILE=~/.bash_profile
else
    PROFILE=~/.profile
fi

# Step 1: Ensure SpotUsage daemon is running
echo "1️⃣  Starting SpotUsage daemon..."
if command -v spotusage &> /dev/null; then
    spotusage daemon start >/dev/null 2>&1 || true
    sleep 2
else
    echo "⚠️  spotusage command not found. Installing..."
    make install-cli || echo "Please run: make install-cli"
    spotusage daemon start >/dev/null 2>&1 || true
    sleep 2
fi

# Verify backend is running
if ! curl -s http://localhost:8000/api/status >/dev/null 2>&1; then
    echo "❌ SpotUsage backend failed to start"
    exit 1
fi
echo "✅ SpotUsage daemon running on ports 8000 (API) and 8080 (gateway)"
echo ""

# Step 2: Configure environment variable
echo "2️⃣  Configuring Claude Code API base URL..."
if grep -q "ANTHROPIC_API_BASE_URL" "$PROFILE" 2>/dev/null; then
    echo "⚠️  ANTHROPIC_API_BASE_URL already in $PROFILE (not overwriting)"
else
    cat >> "$PROFILE" << 'EOF'

# SpotUsage gateway configuration
export ANTHROPIC_API_BASE_URL="http://localhost:8080"
EOF
    echo "✅ Added ANTHROPIC_API_BASE_URL to $PROFILE"
fi
source "$PROFILE" 2>/dev/null || true
echo ""

# Step 3: Create/update config file
echo "3️⃣  Creating Claude config file..."
CONFIG_DIR="${HOME}/.claude"
CONFIG_FILE="${CONFIG_DIR}/config.json"

mkdir -p "$CONFIG_DIR"

if [[ -f "$CONFIG_FILE" ]]; then
    echo "⚠️  $CONFIG_FILE already exists (not overwriting)"
else
    cat > "$CONFIG_FILE" << 'EOF'
{
  "api_base_url": "http://localhost:8080",
  "gateway_enabled": true,
  "usage_tracking": true
}
EOF
    echo "✅ Created $CONFIG_FILE"
fi
echo ""

# Step 4: Set default thresholds
echo "4️⃣  Configuring usage thresholds..."
echo "   Setting session threshold to 70% (default is 75%)"
echo "   Setting weekly threshold to 70% (default is 75%)"
spotusage config set --session-threshold 70 --weekly-threshold 70 >/dev/null 2>&1 || true
echo "✅ Thresholds configured"
echo ""

# Step 5: Verify connectivity
echo "5️⃣  Verifying gateway connectivity..."
GATEWAY_STATUS=$(curl -s http://localhost:8080/health)
if echo "$GATEWAY_STATUS" | grep -q "healthy"; then
    echo "✅ Gateway responding correctly"
else
    echo "⚠️  Gateway response unexpected, but continuing..."
fi
echo ""

# Step 6: Show status
echo "6️⃣  Current Status:"
STATUS=$(spotusage status --json 2>/dev/null || echo "{}")
echo "$STATUS" | jq '.' 2>/dev/null || spotusage status
echo ""

# Step 7: Setup instructions
echo "✅ Setup Complete!"
echo ""
echo "📋 Next Steps:"
echo ""
echo "1. Reload your shell:"
echo "   source $PROFILE"
echo ""
echo "2. Test Claude Code routing:"
echo "   claude \"Say hello\" --verbose"
echo ""
echo "3. Monitor usage in tray app:"
echo "   Look for icon in macOS menu bar (top right)"
echo ""
echo "4. Optional: Add model mappings"
echo "   spotusage models add gpt-4-like claude-opus-4-1"
echo ""
echo "📚 For detailed configuration, see:"
echo "   docs/CLAUDE_CODE_INTEGRATION.md"
echo ""
echo "💡 Pro tip: Use /cron skill for autonomous multi-step tasks"
echo ""
