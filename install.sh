#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"

APP_NAME="am-bridge"
PLIST_NAME="com.ahammednibras.am-bridge.plist"
INSTALL_DIR="$HOME/.local/bin"
LAUNCH_AGENTS_DIR="$HOME/Library/LaunchAgents"
PLIST="$LAUNCH_AGENTS_DIR/$PLIST_NAME"

mkdir -p "$INSTALL_DIR" "$LAUNCH_AGENTS_DIR"
go build -ldflags="-s -w" -o "$INSTALL_DIR/$APP_NAME" .
template=$(mktemp "$LAUNCH_AGENTS_DIR/.am-bridge.XXXXXX")
trap 'rm -f "$template"' EXIT
cp "$PLIST_NAME" "$template"
plutil -replace ProgramArguments.0 -string "$INSTALL_DIR/$APP_NAME" "$template"
plutil -lint "$template"
launchctl unload "$PLIST" 2>/dev/null || true
mv "$template" "$PLIST"
launchctl load "$PLIST"
echo "Installation complete! Logs: tail -f /tmp/am-bridge.log"
