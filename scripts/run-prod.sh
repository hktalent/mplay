#!/bin/sh
# mplay 生产实例：由 launchd 守护，异常退出/被终止后自动拉起。
set -eu
cd /Users/51pwn/MyWork/mplay
export PATH="/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"
LOG_DIR="$HOME/Library/Logs/mplay"
mkdir -p "$LOG_DIR"
LOG="$LOG_DIR/prod.log"
# 超过 20MB 简单轮转一次，避免长期运行把磁盘写满。
if [ -f "$LOG" ] && [ "$(stat -f%z "$LOG" 2>/dev/null || echo 0)" -gt 20971520 ]; then
  mv -f "$LOG" "$LOG.1"
fi
exec >>"$LOG" 2>&1
echo "=== $(date '+%Y-%m-%d %H:%M:%S') launchd 启动 mplay ==="
exec ./bin/mplay -addr 127.0.0.1:8737
