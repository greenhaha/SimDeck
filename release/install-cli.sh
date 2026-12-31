#!/bin/bash
# Opt-in only; never use sudo, replace a file, edit PATH or create a background service.
set -euo pipefail
cd "$(dirname "$0")"
src="$(pwd -P)/simdeck"
[[ "$HOME" = /* && "$HOME" != / ]] || { echo '需要有效的 HOME 目录。' >&2; exit 2; }
dest="$HOME/.local/bin/simdeck"
match() { [[ -L "$dest" && "$(readlink "$dest")" = "$src" ]]; }
[[ $# -le 1 ]] || exit 2
case "${1:-install}" in
  --uninstall)
    if match; then unlink "$dest"; echo "已删除链接：$dest"
    elif [[ -e "$dest" || -L "$dest" ]]; then echo '不是本目录创建的链接，未修改。' >&2; exit 1
    fi
    exit 0 ;;
  install) ;;
  *) echo '使用：bash install-cli.sh [--uninstall]' >&2; exit 2 ;;
esac
for bin in simdeck Frames Controls; do
  [[ -x "./$bin" && -f "./$bin" ]] || { echo '请在完整的 Studio 解压目录运行。' >&2; exit 1; }
done
if ! match; then
  if [[ -e "$dest" || -L "$dest" ]]; then echo "已有其他命令，未覆盖：$dest" >&2; exit 1; fi
  mkdir -p "$HOME/.local/bin"
  ln -s "$src" "$dest"
fi
echo "命令链接：$dest → $src"
echo '请保留当前目录。如不在 PATH 中，在终端执行 export PATH="$HOME/.local/bin:$PATH"'
