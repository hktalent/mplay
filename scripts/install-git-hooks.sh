#!/bin/sh
# 安装本地 git hooks：每次 commit 之后自动把当前分支推送到 origin。
# 用法：./scripts/install-git-hooks.sh
# 卸载：rm .git/hooks/post-commit
set -e
root=$(git rev-parse --show-toplevel)
hooks="$root/.git/hooks"
mkdir -p "$hooks"

cat >"$hooks/post-commit" <<'EOF'
#!/bin/sh
# 提交后自动推送当前分支（后台执行，不阻塞 commit / rebase）
root=$(git rev-parse --show-toplevel 2>/dev/null) || exit 0
cd "$root" || exit 0
br=$(git rev-parse --abbrev-ref HEAD 2>/dev/null)
case "$br" in ""|HEAD) exit 0 ;; esac          # detached HEAD 不推
git remote get-url origin >/dev/null 2>&1 || exit 0

log="$HOME/Library/Logs/mplay/git-push.log"
mkdir -p "$(dirname "$log")" 2>/dev/null
{
  echo "--- $(date '+%Y-%m-%d %H:%M:%S') push $br"
  git push origin "$br" 2>&1
} >>"$log" 2>&1 &
EOF

chmod +x "$hooks/post-commit"
echo "installed: $hooks/post-commit"
